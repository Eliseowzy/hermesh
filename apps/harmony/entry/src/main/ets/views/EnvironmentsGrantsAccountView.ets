// Environments & Grants Deep Management Routes (`EnvironmentsGrantsRouteView`) for HarmonyOS NEXT:
//   - Delegates Account Settings routes (`AccountSettingsRoot`, `Account`, `Sharing`, `Devices`,
//     `Appearance`, `Notifications`, `NetworkDiagnostics`, `Erase`) to `AccountSettingsRouteView`
//   - Re-exports `ManagementSheetDispatcherView` from `./AccountSettingsAndSheetsView`
//   - Implements all 13 Environments & Grants routes:
//     `Machines`/`Environments`, `Machine`, `EnvironmentName`, `EnvironmentHer`, `RemoteDesktop`,
//     `Providers`, `MachineAgent`, `ProviderHistory`, `Network`, `Projects`, `Project`,
//     `Storage`, `StorageProject`, `Grants`, and `Grant`.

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
  rawfileIconForAgent,
  triggerLightHaptic,
  TrustedShieldGlyphView,
} from '../design/Theme';
import {
  AgentSmokeTestDto,
  cleanClientDisplayLabel,
  ClientGrantDto,
  codingAgentTitle,
  createEmptyWorldSnapshot,
  DeviceDto,
  formatDateTime,
  GrantDetailDto,
  kitL,
  L,
  MachineDetailDto,
  MachineDto,
  MachineProviderDetailDto,
  MachineStorageViewDto,
  MachineWorkspaceItemDto,
  NetworkProxyViewDto,
  NormalizedProxyUrlDto,
  normalizeNetworkProxyUrl,
  parseProxyBypassEntries,
  ProjectDto,
  ProxyTestResultDto,
  SessionCardDto,
  StorageCleanupDto,
  WakeItemDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import {
  AppRouteEntry,
  AppSheetEntry,
  AppStore,
  createRouteEntry,
  createSheetEntry,
} from '../model/AppModel';
import {
  AccountSettingsRouteView,
  ManagementSheetDispatcherView,
} from './AccountSettingsAndSheetsView';

export { ManagementSheetDispatcherView };

// --- Static Catalogs & Strict ArkTS Helper Functions ---

const ALL_CODING_AGENT_IDS: Array<string> = [
  'claude',
  'codex',
  'antigravity',
  'cursor',
  'copilot',
  'opencode',
  'qwen',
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

const DOMESTIC_DIRECT_AGENTS: Array<string> = [
  'deepseek',
  'kimi',
  'qwen',
  'qwenpaw',
  'codebuddy',
  'minimax',
];

const MANUAL_INSTALL_UNIX_CMD: string =
  'curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh';
const MANUAL_INSTALL_WIN_CMD: string =
  'irm https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1 | iex';

const LAST_PROVIDER_OP_REQ_IDS: Map<string, string> = new Map<string, string>();

function nextProviderOpRequestId(machineId: string, provider: string): string {
  const reqId: string = `op-${Date.now()}-${Math.floor(Math.random() * 1000000)}`;
  LAST_PROVIDER_OP_REQ_IDS.set(`${machineId}:${provider}`, reqId);
  return reqId;
}

function getLastProviderOpRequestId(machineId: string, provider: string): string {
  return LAST_PROVIDER_OP_REQ_IDS.get(`${machineId}:${provider}`) ?? '';
}

function manualUpdateCommandForPlatform(platform: string): string {
  return platform.toLowerCase().startsWith('windows')
    ? MANUAL_INSTALL_WIN_CMD
    : MANUAL_INSTALL_UNIX_CMD;
}

function providerManagedPackageName(agent: string): string {
  if (agent === 'claude') return '@anthropic-ai/claude-code';
  if (agent === 'codex') return '@openai/codex';
  if (agent === 'copilot') return '@github/copilot';
  if (agent === 'opencode') return '@opencode/cli';
  if (agent === 'qwen') return '@qwen-code/qwen-code';
  if (agent === 'auggie') return '@augmentcode/auggie';
  if (agent === 'kimi') return '@moonshot-ai/kimi-code';
  if (agent === 'qoder') return '@qoder-ai/qodercli';
  if (agent === 'qoder-cn') return '@qodercn-ai/qoderclicn';
  if (agent === 'codebuddy') return '@tencent-ai/codebuddy-code';
  if (agent === 'minimax') return '@minimax-ai/code';
  if (agent === 'grok') return '@xai-official/grok';
  return '';
}

function providerPackageSpecText(agent: string, p: MachineProviderDetailDto | null): string {
  const pkg: string = providerManagedPackageName(agent);
  if (pkg.length === 0) return '';
  if (p !== null && p.targetVersion.length > 0) {
    return `${pkg}@${p.targetVersion}`;
  }
  return pkg;
}

function providerPriorityRank(agent: string): number {
  if (agent === 'claude') return 0;
  if (agent === 'codex') return 1;
  return 2;
}

function isRootMaintenanceDisabledOnDetail(detail: MachineDetailDto | null): boolean {
  if (detail === null || detail.providers.length === 0) return false;
  let sawRoot: boolean = false;
  for (let i = 0; i < detail.providers.length; i++) {
    const p: MachineProviderDetailDto = detail.providers[i];
    if (p.account === 'root') sawRoot = true;
    if (p.managedVersion.length > 0 || p.targetVersion.length > 0) return false;
  }
  return sawRoot;
}

function canManageProviderOnMachine(
  agent: string,
  m: MachineDto | null,
  detail: MachineDetailDto | null
): boolean {
  if (providerManagedPackageName(agent).length === 0) return false;
  if (isRootMaintenanceDisabledOnDetail(detail)) return false;
  if (m !== null && m.platform.length > 0) {
    const plat: string = m.platform.toLowerCase();
    if (plat.startsWith('windows')) return false;
    if (plat.startsWith('darwin/') && plat !== 'darwin/arm64') return false;
  }
  return true;
}

function machineSupportsRemoteDesktop(m: MachineDto): boolean {
  return !m.local && (m.screenAvailable || m.screenOff || m.screenError.length > 0);
}

function launchRemoteDesktopForMachine(m: MachineDto): void {
  if (m.local || !m.online) return;
  if (m.screenOff) {
    AppStore.instance.showToast(
      L('Remote Desktop is turned off on “%@”. Turn it on in Environment Settings.', m.name)
    );
    return;
  }
  if (m.screenError === 'screen_recording') {
    AppStore.instance.showToast(
      L('Grant Screen Recording on “%@” to view and control its screen.', m.name)
    );
    return;
  }
  if (m.screenError === 'consent') {
    AppStore.instance.showToast(
      L(
        '“%@” is waiting for desktop permission at its screen (or run “hermeshd screen allow”).',
        m.name
      )
    );
    return;
  }
  AppStore.instance.openRemoteDesktopWithAuth(
    m.machineId,
    m.name,
    m.platform.toLowerCase().startsWith('linux')
  );
}

function isVerifiedDomainGrant(label: string): boolean {
  const trimmed: string = label.trim();
  if (!trimmed.endsWith(')')) return false;
  const openIdx: number = trimmed.lastIndexOf(' (');
  if (openIdx <= 0) return false;
  const name: string = trimmed.slice(0, openIdx);
  const host: string = trimmed.slice(openIdx + 2, trimmed.length - 1).toLowerCase();
  if (host.length === 0) return false;
  if (name === 'Muse') return host === 'meta.ai' || host.endsWith('.meta.ai');
  if (name === 'ChatGPT') return host === 'chatgpt.com' || host.endsWith('.chatgpt.com');
  if (name === 'Claude') return host === 'claude.ai' || host.endsWith('.claude.ai');
  if (name === 'Grok Bot') {
    return (
      host === 'cursor.com' ||
      host.endsWith('.cursor.com') ||
      host === 'anysphere.cursor-mcp' ||
      host.endsWith('.anysphere.cursor-mcp')
    );
  }
  if (name === 'Cursor') return host === 'cursor.com' || host.endsWith('.cursor.com');
  return cleanClientDisplayLabel(trimmed) !== trimmed;
}

function resolveGrantAgentId(
  label: string,
  iconSpec: string,
  herMachineId: string,
  custodian: string
): string {
  if (iconSpec.startsWith('app:')) {
    return iconSpec.slice(4);
  }
  if (herMachineId.length > 0 && iconSpec.length === 0) {
    return 'her';
  }
  const cleanedLabel: string = cleanClientDisplayLabel(label).trim();
  const baseLabel: string = cleanedLabel.length > 0 ? cleanedLabel : label.trim();
  if (iconSpec.length > 0) {
    return `~${baseLabel}`;
  }
  if (
    custodian.length > 0 &&
    label.trim().endsWith(')') &&
    label.lastIndexOf(' (') > 0 &&
    !isVerifiedDomainGrant(label)
  ) {
    return `~${baseLabel}`;
  }
  if (rawfileIconForAgent(baseLabel).length > 0) {
    return baseLabel;
  }
  const lower: string = baseLabel.toLowerCase();
  if (lower.includes('claude')) return 'claude';
  if (lower.includes('chatgpt') || lower.includes('codex') || lower.includes('openai')) {
    return 'codex';
  }
  if (lower.includes('grok bot') || lower.includes('grokbot')) return 'grokbot';
  if (lower.includes('grok')) return 'grok';
  if (lower.includes('muse')) return 'muse';
  if (lower.includes('openclaw')) return 'openclaw';
  if (lower.includes('antigravity')) return 'antigravity';
  if (lower.includes('gemini')) return 'gemini';
  if (lower.includes('cursor')) return 'cursor';
  if (lower.includes('copilot')) return 'copilot';
  if (lower.includes('opencode')) return 'opencode';
  if (lower.includes('deepseek')) return 'deepseek';
  if (lower.includes('qwenpaw')) return 'qwenpaw';
  if (lower.includes('qwen')) return 'qwen';
  if (lower.includes('kimi')) return 'kimi';
  if (lower.includes('minimax')) return 'minimax';
  if (lower.includes('kiro')) return 'kiro';
  if (lower.includes('codebuddy')) return 'codebuddy';
  if (lower.includes('qoder')) return 'qoder';
  if (lower.includes('goose')) return 'goose';
  if (lower.includes('auggie')) return 'auggie';
  if (lower.includes('omp')) return 'omp';
  return baseLabel.length > 0 ? baseLabel : 'A';
}

function providerInstallDocUrl(agent: string): string {
  if (agent === 'claude') return 'https://code.claude.com/docs/en/setup';
  if (agent === 'codex') return 'https://github.com/openai/codex';
  if (agent === 'antigravity') return 'https://github.com/google-antigravity/antigravity-cli';
  if (agent === 'cursor') return 'https://cursor.com/docs/cli/installation';
  if (agent === 'qwenpaw') return 'https://github.com/agentscope-ai/QwenPaw';
  if (agent === 'goose') return 'https://github.com/aaif-goose/goose';
  if (agent === 'omp') return 'https://omp.sh/docs/install';
  if (agent === 'kiro') return 'https://kiro.dev/docs/getting-started/installation/';
  if (agent === 'deepseek') return 'https://github.com/deepseek-ai/deepseek-harness';
  if (agent === 'minimax') return 'https://code.minimax.io';
  return '';
}

function providerLoginCommand(agent: string): string {
  if (agent === 'claude') return 'claude';
  if (agent === 'codex') return 'codex login';
  if (agent === 'antigravity') return 'hermesh agent login antigravity';
  if (agent === 'copilot') return 'copilot';
  if (agent === 'opencode') return 'opencode auth login';
  if (agent === 'qoder') return 'qodercli';
  if (agent === 'qoder-cn') return 'qoderclicn';
  if (agent === 'qwen') return 'qwen';
  if (agent === 'qwenpaw') return 'qwenpaw models config';
  if (agent === 'kimi') return 'kimi';
  if (agent === 'codebuddy') return 'codebuddy';
  if (agent === 'minimax') return 'mcode login';
  if (agent === 'grok') return 'grok';
  if (agent === 'auggie') return 'auggie login';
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

function formatBytesText(bytes: number): string {
  const safe: number = Math.max(0, bytes);
  if (safe < 1024) return `${Math.round(safe)} B`;
  const kb: number = safe / 1024;
  if (kb < 1024) return `${kb.toFixed(kb >= 100 ? 0 : 1)} KB`;
  const mb: number = kb / 1024;
  if (mb < 1024) return `${mb.toFixed(mb >= 100 ? 0 : 1)} MB`;
  const gb: number = mb / 1024;
  if (gb < 1024) return `${gb.toFixed(gb >= 100 ? 0 : 1)} GB`;
  const tb: number = gb / 1024;
  return `${tb.toFixed(1)} TB`;
}

function parseVersionNumbers(ver: string): Array<number> | null {
  const trimmed: string = ver.trim().replace(/^v/i, '');
  const core: string = trimmed.split('-')[0];
  if (core.length === 0) return null;
  const parts: Array<string> = core.split('.');
  if (parts.length < 2) return null;
  const nums: Array<number> = [];
  for (let i = 0; i < parts.length; i++) {
    const n: number = Number.parseInt(parts[i], 10);
    if (!Number.isFinite(n)) return null;
    nums.push(n);
  }
  return nums;
}

function isNewerReleaseVersion(candidate: string, current: string): boolean {
  if (candidate.length === 0 || current.length === 0) return false;
  const a: Array<number> | null = parseVersionNumbers(candidate);
  const b: Array<number> | null = parseVersionNumbers(current);
  if (a === null || b === null) return candidate !== current;
  const len: number = Math.max(a.length, b.length);
  for (let i = 0; i < len; i++) {
    const av: number = i < a.length ? a[i] : 0;
    const bv: number = i < b.length ? b[i] : 0;
    if (av > bv) return true;
    if (av < bv) return false;
  }
  return !candidate.includes('-') && current.includes('-');
}

function isProviderOpActive(phase: string): boolean {
  return (
    phase === 'preflight' ||
    phase === 'waiting' ||
    phase === 'installing' ||
    phase === 'verifying'
  );
}

function providerPhaseText(phase: string): string {
  if (phase === 'preflight') return L('Checking Requirements');
  if (phase === 'waiting') return L('Waiting for Machine to Be Idle');
  if (phase === 'installing') return L('Running Installer');
  if (phase === 'verifying') return L('Verifying Command-Line Tool');
  if (phase === 'succeeded') return L('Completed');
  if (phase === 'failed') return L('Failed');
  if (phase === 'cancelled') return L('Cancelled');
  if (phase === 'interrupted') return L('Interrupted');
  return L('Unknown');
}

function providerActionText(action: string): string {
  if (action === 'install') return L('Install');
  if (action === 'update') return L('Update');
  if (action === 'verify') return L('Check Again');
  if (action === 'cancel') return L('Cancel');
  return L('Unknown');
}

function effortLabelText(effort: string): string {
  if (effort === 'off') return L('Off');
  if (effort === 'low') return L('Low');
  if (effort === 'medium') return L('Medium');
  if (effort === 'high') return L('High');
  if (effort === 'xhigh') return L('Extra High');
  if (effort === 'max') return L('Max');
  if (effort === 'ultra') return L('Ultra');
  return effort;
}

function shortProxyEndpoint(url: string): string {
  const lower: string = url.toLowerCase();
  if (lower.startsWith('http://')) return url.slice(7);
  if (lower.startsWith('https://')) return url.slice(8);
  return url;
}

function isStorageCleanupRunning(cleanup: StorageCleanupDto | null): boolean {
  if (cleanup === null) return false;
  return (
    cleanup.phase === 'releasing_worktrees' ||
    cleanup.phase === 'compacting_data' ||
    cleanup.phase === 'purging_disk'
  );
}

function extractHostLabel(rawUrl: string): string {
  const trimmed: string = rawUrl.trim();
  if (trimmed.length === 0) return 'Hermesh';
  const schemeIdx: number = trimmed.indexOf('://');
  const rest: string = schemeIdx >= 0 ? trimmed.slice(schemeIdx + 3) : trimmed;
  const slashIdx: number = rest.indexOf('/');
  const authority: string = slashIdx >= 0 ? rest.slice(0, slashIdx) : rest;
  const atIdx: number = authority.lastIndexOf('@');
  const hostPort: string = atIdx >= 0 ? authority.slice(atIdx + 1) : authority;
  return hostPort.length > 0 ? hostPort : trimmed;
}

function isAccountSettingsRoute(kind: string): boolean {
  return (
    kind === 'AccountSettingsRoot' ||
    kind === 'Account' ||
    kind === 'Sharing' ||
    kind === 'Devices' ||
    kind === 'Appearance' ||
    kind === 'Notifications' ||
    kind === 'NetworkDiagnostics' ||
    kind === 'Erase'
  );
}

function resolveRouteMachineId(route: AppRouteEntry): string {
  return route.machineId.length > 0 ? route.machineId : route.id;
}

function resolveRouteProjectId(route: AppRouteEntry): string {
  if (route.projectId.length > 0) return route.projectId;
  if (route.extra.length > 0) return route.extra;
  return route.id;
}

function resolveRouteProviderId(route: AppRouteEntry): string {
  if (route.providerId.length > 0) return route.providerId;
  if (route.extra.length > 0) return route.extra;
  return route.id;
}

function shouldShowBackButton(): boolean {
  return AppStore.instance.routeStack.length > 0 || AppStore.instance.accountSheetOpen;
}

function shouldShowDrawerButton(): boolean {
  return (
    !shouldShowBackButton() &&
    !AppStore.instance.isSidebarExpanded() &&
    !AppStore.instance.isRailVisible()
  );
}

// --- Shared Navigation Top Bar Component ---

@Component
struct EnvRouteHeaderBar {
  @Prop title: string = '';
  @Prop forceBack: boolean = false;
  @Prop trailingText: string = '';
  @Prop trailingDisabled: boolean = false;
  @Prop trailingFilled: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;
  onTrailingClick: () => void = () => {};

  @State syncText: string = AppStore.instance.syncText;
  @State syncOffline: boolean = AppStore.instance.syncOffline;
  private unsubSync: (() => void) | null = null;

  aboutToAppear(): void {
    this.syncText = AppStore.instance.syncText;
    this.syncOffline = AppStore.instance.syncOffline;
    this.unsubSync = AppStore.instance.subscribe(() => {
      this.syncText = AppStore.instance.syncText;
      this.syncOffline = AppStore.instance.syncOffline;
    });
  }

  aboutToDisappear(): void {
    if (this.unsubSync !== null) {
      this.unsubSync();
      this.unsubSync = null;
    }
  }

  private showBack(): boolean {
    return this.forceBack || shouldShowBackButton();
  }

  private showMenu(): boolean {
    return !this.showBack() && shouldShowDrawerButton();
  }

  build() {
    Row({ space: 10 }) {
      if (this.showBack()) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'chevron.left',
            sizeVp: 17,
            color: this.palette.ink,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .accessibilityDescription(L('Back'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.popRoute();
        })
      } else if (this.showMenu()) {
        Stack({ alignContent: Alignment.Center }) {
          HermeshSymbol({
            name: 'sidebar.left',
            sizeVp: 17,
            color: this.palette.ink,
          })
        }
        .width(36)
        .height(36)
        .borderRadius(18)
        .backgroundColor(this.palette.surfaceElevated)
        .border({ width: 0.5, color: this.palette.borderSubtle })
        .accessibilityDescription(L('Menu'))
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.setDrawerOpen(true);
        })
      }

      Column({ space: 2 }) {
        Text(this.title)
          .fontSize(this.syncText.length > 0 ? 17 : 19)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        if (this.syncText.length > 0) {
          Text(this.syncText)
            .fontSize(11.5)
            .fontColor(this.syncOffline ? this.palette.warning : this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (this.trailingText.length > 0) {
        if (this.trailingText === '+') {
          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'plus',
              sizeVp: 17,
              color: '#FFFFFF',
            })
          }
          .width(36)
          .height(36)
          .borderRadius(18)
          .backgroundColor(this.palette.brandAccent)
          .opacity(this.trailingDisabled ? 0.4 : 1)
          .enabled(!this.trailingDisabled)
          .onClick(() => {
            if (!this.trailingDisabled) {
              triggerLightHaptic();
              this.onTrailingClick();
            }
          })
        } else {
          Text(this.trailingText)
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.trailingFilled ? '#FFFFFF' : this.palette.ink)
            .backgroundColor(
              this.trailingFilled ? this.palette.brandAccent : this.palette.surfaceElevated
            )
            .borderRadius(16)
            .border({ width: this.trailingFilled ? 0 : 0.5, color: this.palette.borderSubtle })
            .padding({ left: 14, right: 14, top: 7, bottom: 7 })
            .opacity(this.trailingDisabled ? 0.4 : 1)
            .onClick(() => {
              if (!this.trailingDisabled) {
                triggerLightHaptic();
                this.onTrailingClick();
              }
            })
        }
      }
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 10 })
    .border({ width: { bottom: 0.5 }, color: this.palette.borderSubtle })
  }
}

// --- 1. Environments List (`Machines` / `Environments`) ---

@Component
struct MachinesListView {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private findMachineById(machineId: string): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === machineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private isTrustedDevice(machineId: string): boolean {
    for (let i = 0; i < this.world.devices.length; i++) {
      if (this.world.devices[i].machineId === machineId) {
        return true;
      }
    }
    return false;
  }

  private subtitleText(m: MachineDto): string {
    if (m.online) {
      return formatPlatformLabel(m.platform);
    }
    const whenText: string = m.lastSeenSec > 0 ? formatDateTime(m.lastSeenSec) : L('a long time ago');
    return L('Last online %@', whenText);
  }

  @Builder
  renderMachineRowContextMenu(machineId: string) {
    Menu() {
      if (this.findMachineById(machineId) !== null) {
        if (
          this.findMachineById(machineId)!.online &&
          machineSupportsRemoteDesktop(this.findMachineById(machineId)!)
        ) {
          MenuItem({ content: L('Remote Desktop') })
            .onClick(() => {
              const target: MachineDto | null = this.findMachineById(machineId);
              if (target !== null) {
                triggerLightHaptic();
                launchRemoteDesktopForMachine(target);
              }
            })
        } else if (
          !this.findMachineById(machineId)!.local &&
          !this.findMachineById(machineId)!.online
        ) {
          MenuItem({ content: L('Remote Desktop'), labelInfo: L('Offline') })
            .enabled(false)
        }

        MenuItem({ content: L('New Session on %@', this.findMachineById(machineId)!.name) })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot('NewSession', machineId);
          })
      }
    }
  }

  build() {
    Column() {
      EnvRouteHeaderBar({
        title: L('Environments'),
        trailingText: '+',
        palette: this.palette,
        onTrailingClick: () => {
          AppStore.instance.openSheet(createSheetEntry('AddMachine'));
        },
      })

      Scroll() {
        Column({ space: 12 }) {
          if (this.world.machines.length === 0) {
            Column({ space: 12 }) {
              if (!this.world.loaded) {
                MovingMarkView({
                  sizeVp: 34,
                  motion: 'pulse',
                  isDark: this.palette.isDark,
                })
              } else {
                HermeshSymbol({
                  name: 'desktopcomputer',
                  sizeVp: 32,
                  color: this.palette.inkTertiary,
                })
              }
              Text(this.world.loaded ? L('No environments yet.') : L('Reading your environments…'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .padding({ top: 52, bottom: 52 })
            .alignItems(HorizontalAlign.Center)
          } else {
            Column() {
              ForEach(
                this.world.machines,
                (m: MachineDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 64 })
                    }
                    Row({ space: 12 }) {
                      EnvironmentBadgeView({
                        platform: m.platform,
                        machineName: m.name,
                        online: m.online,
                        sizeVp: 36,
                        tiled: true,
                        showDot: true,
                        isDark: this.palette.isDark,
                      })

                      Column({ space: 2 }) {
                        Row({ space: 6 }) {
                          Text(m.name)
                            .fontSize(15.5)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(m.online ? this.palette.ink : this.palette.inkSecondary)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                          if (this.isTrustedDevice(m.machineId)) {
                            TrustedShieldGlyphView({
                              sizeVp: 16,
                              color: this.palette.success,
                            })
                          }
                        }

                        Text(this.subtitleText(m))
                          .fontSize(12.5)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      if (m.online && !m.paused && m.runningSessions > 0) {
                        Text(L('%lld running', m.runningSessions))
                          .fontSize(12.5)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')
                      } else if (m.online && m.paused) {
                        Text(L('Paused'))
                          .fontSize(12.5)
                          .fontColor(this.palette.indicatorOrange)
                      }

                      HermeshSymbol({
                        name: 'chevron.right',
                        sizeVp: 14,
                        color: this.palette.inkTertiary,
                      })
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 56 })
                    .padding({ left: 16, right: 16, top: 11, bottom: 11 })
                    .onClick(() => {
                      triggerLightHaptic();
                      AppStore.instance.pushRoute(createRouteEntry('Machine', m.machineId, m.machineId));
                    })
                    .bindContextMenu(this.renderMachineRowContextMenu(m.machineId), ResponseType.LongPress)
                  }
                },
                (m: MachineDto) =>
                  `m-${m.machineId}-${m.online}-${m.paused}-${m.runningSessions}-${m.name}-${m.screenOff}-${m.screenAvailable}-${this.palette.isDark}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })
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
  }
}

// --- 2. Single Environment Detail (`Machine`) ---

@Component
struct MachineDetailRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State cachedStorage: MachineStorageViewDto | null = null;
  @State showReconnectHelp: boolean = false;
  @State showReconnectDetails: boolean = false;
  @State showUpdateConfirm: boolean = false;
  @State showManualUpdateHelp: boolean = false;
  @State showRemoveConfirm: boolean = false;
  @State busyAction: boolean = false;

  aboutToAppear(): void {
    this.primeAgentsAndStorage();
  }

  private primeAgentsAndStorage(): void {
    const eng = AppStore.instance.getEngine();
    const m: MachineDto | null = this.findMachine();
    if (eng === null || m === null || !m.online) return;
    if (m.agents.length === 0) {
      eng.checkMachineAgents(this.machineId, false, false).catch(() => {});
    }
    eng
      .loadMachineStorage(this.machineId, true)
      .then((st: MachineStorageViewDto) => {
        this.cachedStorage = st;
      })
      .catch(() => {});
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) {
        return this.world.machines[i];
      }
    }
    return null;
  }

  private mustMachine(): MachineDto {
    return this.findMachine()!;
  }

  private getDetail(): MachineDetailDto | null {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return null;
    return eng.getMachineDetail(this.machineId);
  }

  private findTrustedDevice(): DeviceDto | null {
    for (let i = 0; i < this.world.devices.length; i++) {
      if (this.world.devices[i].machineId === this.machineId) {
        return this.world.devices[i];
      }
    }
    return null;
  }

  private stateCapsuleText(m: MachineDto, detail: MachineDetailDto | null): string {
    const updPhase: string = detail !== null ? detail.updatePhase : '';
    if (!m.online && updPhase.length > 0) return L('Updating…');
    if (!m.online) {
      const seen: string = m.lastSeenSec > 0 ? formatDateTime(m.lastSeenSec) : L('a long time ago');
      return L('Offline · last online %@', seen);
    }
    if (m.paused) return L('Paused');
    if (m.runningSessions > 0) return L('Online · %lld tasks running', m.runningSessions);
    return L('Online');
  }

  private stateDotColor(m: MachineDto): string {
    if (!m.online) return m.unreachableError.length > 0 ? this.palette.danger : this.palette.inkTertiary;
    return m.paused ? this.palette.warning : this.palette.success;
  }

  private providersSummary(m: MachineDto, detail: MachineDetailDto | null): string {
    if (!m.online) return '—';
    if (detail !== null && detail.providers.length > 0) {
      let ready: number = 0;
      let unsigned: number = 0;
      let disabled: number = 0;
      for (let i = 0; i < detail.providers.length; i++) {
        const p: MachineProviderDetailDto = detail.providers[i];
        if (!p.available) continue;
        if (p.disabled) {
          disabled += 1;
        } else if (p.loggedIn) {
          ready += 1;
        } else {
          unsigned += 1;
        }
      }
      let out: string = L('%lld available', ready);
      if (unsigned > 0) out = `${out} · ${unsigned}`;
      if (disabled > 0) out = `${out}${L(' · %lld disabled', disabled)}`;
      return out;
    }
    let avail: number = 0;
    for (let i = 0; i < m.agents.length; i++) {
      if (m.agents[i].available && m.agents[i].loggedIn) avail += 1;
    }
    return L('%lld available', avail);
  }

  private projectsCount(): number {
    let count: number = 0;
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === this.machineId) count += 1;
    }
    return count;
  }

  private hasRemoteDesktopSection(m: MachineDto): boolean {
    return machineSupportsRemoteDesktop(m);
  }

  private remoteDesktopSummary(m: MachineDto): string {
    if (!m.online) return '—';
    if (m.screenOff) return L('Off');
    if (
      m.screenError === 'screen_recording' ||
      m.screenError === 'consent' ||
      (m.platform.startsWith('darwin') && m.screenAvailable && !m.screenCanControl)
    ) {
      return L('Needs Permission');
    }
    if (m.screenError === 'locked') return L('Locked');
    if (m.screenViewer.length > 0) return m.screenViewer;
    return L('On');
  }

  private storageSummary(m: MachineDto): string {
    if (!m.online) return '—';
    const st: MachineStorageViewDto | null = this.cachedStorage;
    if (st === null) return m.diskFreeGb.length > 0 ? m.diskFreeGb : '';
    let total: number = st.dataTotalBytes;
    for (let i = 0; i < st.workspaces.length; i++) {
      total += st.workspaces[i].sizeBytes;
    }
    if (isStorageCleanupRunning(st.cleanup)) {
      return total > 0 ? L('Cleaning · %@', formatBytesText(total)) : L('Cleaning…');
    }
    return formatBytesText(total);
  }

  private hasDaemonUpdate(m: MachineDto, detail: MachineDetailDto | null): boolean {
    const avail: string =
      detail !== null && detail.availableUpdateVersion.length > 0
        ? detail.availableUpdateVersion
        : m.availableUpdateVersion;
    if (avail.length === 0) return false;
    return isNewerReleaseVersion(avail, m.version);
  }

  private canRemoteUpdateDaemon(m: MachineDto, detail: MachineDetailDto | null): boolean {
    return m.online && (m.updateSupported || (detail !== null && detail.updateSupported));
  }

  private availableDaemonVersion(m: MachineDto, detail: MachineDetailDto | null): string {
    if (detail !== null && detail.availableUpdateVersion.length > 0) {
      return detail.availableUpdateVersion;
    }
    return m.availableUpdateVersion;
  }

  private machineHasHerData(m: MachineDto, detail: MachineDetailDto | null): boolean {
    return m.herEnabled || (detail !== null && detail.herHasData);
  }

  private runDaemonUpdate(whenIdle: boolean): void {
    const m: MachineDto | null = this.findMachine();
    const detail: MachineDetailDto | null = this.getDetail();
    if (m === null || !this.canRemoteUpdateDaemon(m, detail)) {
      this.showUpdateConfirm = false;
      this.showManualUpdateHelp = true;
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busyAction) return;
    this.busyAction = true;
    this.showUpdateConfirm = false;
    eng
      .updateMachineDaemon(this.machineId, whenIdle)
      .catch((err: Error) => {
        AppStore.instance.showProblem(err.message);
      })
      .finally(() => {
        this.busyAction = false;
      });
  }

  private runRemoveEnvironment(eraseHer: boolean): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busyAction) return;
    this.busyAction = true;
    this.showRemoveConfirm = false;
    AppStore.instance.expectInAppSigning();
    eng
      .removeEnvironmentOrDevice(this.machineId, eraseHer)
      .then(() => {
        AppStore.instance.popRoute();
      })
      .catch((err: Error) => {
        AppStore.instance.showProblem(err.message);
      })
      .finally(() => {
        this.busyAction = false;
      });
  }

  private removeAlertTitle(m: MachineDto): string {
    const dev: DeviceDto | null = this.findTrustedDevice();
    if (dev !== null) {
      return L('Remove the trusted device “%@”?', dev.label);
    }
    return L('Remove the environment “%@”?', m.name);
  }

  private removeAlertBody(m: MachineDto, detail: MachineDetailDto | null): string {
    const dev: DeviceDto | null = this.findTrustedDevice();
    const base: string =
      dev !== null
        ? L(
            'This device will immediately lose approval rights and its own machine will be removed. Machines and agents it previously approved will be re-signed by this iPhone so they keep working (requires Face ID).'
          )
        : L(
            'This environment will disconnect immediately and running tasks will stop. You will need to pair it again to reconnect.'
          );
    if (!this.machineHasHerData(m, detail)) {
      return base;
    }
    if (m.online) {
      return `${base}\n\n${L(
        'Kept, Her’s data stays on it. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins there, and can’t be undone.'
      )}`;
    }
    return `${base}\n\n${L('Her’s data stays on it: it’s offline, so it can’t be erased now.')}`;
  }

  @Builder
  renderMachineDetailContextMenu() {
    Menu() {
      if (this.findMachine() !== null) {
        if (this.mustMachine().online && machineSupportsRemoteDesktop(this.mustMachine())) {
          MenuItem({ content: L('Remote Desktop') })
            .onClick(() => {
              const target: MachineDto | null = this.findMachine();
              if (target !== null) {
                triggerLightHaptic();
                launchRemoteDesktopForMachine(target);
              }
            })
        } else if (!this.mustMachine().local && !this.mustMachine().online) {
          MenuItem({ content: L('Remote Desktop'), labelInfo: L('Offline') })
            .enabled(false)
        }

        MenuItem({ content: L('New Session on %@', this.mustMachine().name) })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.openRoot('NewSession', this.machineId);
          })
      }
    }
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: this.findMachine()?.name ?? L('Environments'),
          forceBack: true,
          palette: this.palette,
        })

        if (this.findMachine() === null) {
          Column({ space: 12 }) {
            HermeshSymbol({
              name: 'desktopcomputer',
              sizeVp: 36,
              color: this.palette.inkTertiary,
            })
            Text(L('This environment is gone'))
              .fontSize(15)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else {
          this.renderMachineBody()
        }
      }
      .width('100%')
      .height('100%')

      if (this.showReconnectHelp && this.findMachine() !== null) {
        this.renderReconnectModal()
      }

      if (this.showUpdateConfirm && this.findMachine() !== null) {
        this.renderUpdateConfirmModal()
      }

      if (this.showManualUpdateHelp && this.findMachine() !== null) {
        this.renderManualUpdateModal()
      }

      if (this.showRemoveConfirm && this.findMachine() !== null) {
        this.renderRemoveConfirmModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderMachineBody() {
    Scroll() {
      Column({ space: 16 }) {
        // Hero Section + Quick Actions + Long-press Context Menu
        Column({ space: 8 }) {
          EnvironmentBadgeView({
            platform: this.mustMachine().platform,
            machineName: this.mustMachine().name,
            online: this.mustMachine().online,
            sizeVp: 60,
            tiled: true,
            showDot: false,
            isDark: this.palette.isDark,
          })

          Row({ space: 6 }) {
            Text(this.mustMachine().name)
              .fontSize(21)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            if (this.findTrustedDevice() !== null) {
              TrustedShieldGlyphView({
                sizeVp: 18,
                color: this.palette.success,
              })
            }
          }

          if (formatPlatformLabel(this.mustMachine().platform).length > 0) {
            Text(formatPlatformLabel(this.mustMachine().platform))
              .fontSize(13)
              .fontColor(this.palette.inkSecondary)
          }

          Row({ space: 6 }) {
            Row()
              .width(7)
              .height(7)
              .borderRadius(4)
              .backgroundColor(this.stateDotColor(this.mustMachine()))
            Text(this.stateCapsuleText(this.mustMachine(), this.getDetail()))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .fontFeature('"tnum" 1')
          }
          .padding({ left: 12, right: 12, top: 5, bottom: 5 })
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(16)

          if (this.mustMachine().online) {
            Row({ space: 8 }) {
              Row({ space: 6 }) {
                HermeshSymbol({
                  name: 'square.and.pencil',
                  sizeVp: 14,
                  color: this.palette.ink,
                })
                Text(L('New Session'))
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              .height(34)
              .padding({ left: 14, right: 14 })
              .backgroundColor(this.palette.surface)
              .borderRadius(17)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openRoot('NewSession', this.machineId);
              })

              if (machineSupportsRemoteDesktop(this.mustMachine())) {
                Row({ space: 6 }) {
                  HermeshSymbol({
                    name: 'display',
                    sizeVp: 14,
                    color: this.palette.ink,
                  })
                  Text(L('Remote Desktop'))
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                }
                .height(34)
                .padding({ left: 14, right: 14 })
                .backgroundColor(this.palette.surface)
                .borderRadius(17)
                .border({ width: 0.5, color: this.palette.borderSubtle })
                .onClick(() => {
                  const target: MachineDto | null = this.findMachine();
                  if (target !== null) {
                    triggerLightHaptic();
                    launchRemoteDesktopForMachine(target);
                  }
                })
              }
            }
            .margin({ top: 4 })
          }
        }
        .width('100%')
        .padding({ top: 6, bottom: 4 })
        .alignItems(HorizontalAlign.Center)
        .bindContextMenu(this.renderMachineDetailContextMenu(), ResponseType.LongPress)

        // Paused Orange Banner (matching Environments.swift:164-177)
        if (this.mustMachine().online && this.mustMachine().paused) {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'pause.circle.fill',
              sizeVp: 20,
              color: this.palette.indicatorOrange,
            })

            Column({ space: 3 }) {
              Text(L('Not accepting new tasks'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              Text(L('Running tasks go on; new ones start once you resume.'))
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            Button(L('Resume'))
              .height(34)
              .padding({ left: 14, right: 14 })
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.indicatorOrange)
              .fontColor('#FFFFFF')
              .borderRadius(14)
              .onClick(() => {
                triggerLightHaptic();
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  AppStore.instance.expectInAppSigning();
                  eng.setMachinePaused(this.machineId, false).catch((e: Error) => {
                    AppStore.instance.showProblem(e.message);
                  });
                }
              })
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 14, bottom: 14 })
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.indicatorOrange })
        }

        // Offline Reconnect Card
        if (
          !this.mustMachine().online &&
          (this.getDetail() === null || this.getDetail()!.updatePhase.length === 0)
        ) {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'questionmark.circle',
              sizeVp: 19,
              color: this.palette.brandAccent,
            })
            Text(L('How to Reconnect'))
              .fontSize(15)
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
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .onClick(() => {
            triggerLightHaptic();
            this.showReconnectDetails = false;
            this.showReconnectHelp = true;
          })
        }

        // Core Environment Capabilities Card: Providers, Projects, Her
        Column() {
          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'terminal',
              sizeVp: 18,
              color: this.palette.ink,
            })
            Text(L('Agent Providers'))
              .fontSize(15)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Text(this.providersSummary(this.mustMachine(), this.getDetail()))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .fontFeature('"tnum" 1')
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.pushRoute(createRouteEntry('Providers', this.machineId, this.machineId));
          })

          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 46 })

          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'folder',
              sizeVp: 18,
              color: this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary,
            })
            Text(L('Projects'))
              .fontSize(15)
              .fontColor(this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary)
              .layoutWeight(1)
            Text(this.mustMachine().online ? `${this.projectsCount()}` : '—')
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .fontFeature('"tnum" 1')
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .opacity(this.mustMachine().online ? 1 : 0.55)
          .onClick(() => {
            if (this.mustMachine().online) {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('Projects', this.machineId, this.machineId));
            }
          })

          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 46 })

          Row({ space: 12 }) {
            HerSmallCatView({
              sizeVp: 18,
              strokeHex: this.palette.ink,
              filled: false,
            })
            Text('Her')
              .fontSize(15)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
            Text(this.mustMachine().herEnabled ? L('On') : L('Off'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .onClick(() => {
            triggerLightHaptic();
            AppStore.instance.pushRoute(createRouteEntry('EnvironmentHer', this.machineId, this.machineId));
          })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        // Remote Desktop Card
        if (this.hasRemoteDesktopSection(this.mustMachine())) {
          Column() {
            Row({ space: 12 }) {
              HermeshSymbol({
                name: 'display',
                sizeVp: 18,
                color: this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary,
              })
              Text(L('Remote Desktop'))
                .fontSize(15)
                .fontColor(this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary)
                .layoutWeight(1)
              Text(this.remoteDesktopSummary(this.mustMachine()))
                .fontSize(13.5)
                .fontColor(
                  this.remoteDesktopSummary(this.mustMachine()) === L('Needs Permission')
                    ? this.palette.indicatorOrange
                    : this.palette.inkSecondary
                )
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              HermeshSymbol({
                name: 'chevron.right',
                sizeVp: 14,
                color: this.palette.inkTertiary,
              })
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .opacity(this.mustMachine().online ? 1 : 0.55)
            .onClick(() => {
              if (this.mustMachine().online) {
                triggerLightHaptic();
                AppStore.instance.pushRoute(
                  createRouteEntry('RemoteDesktop', this.machineId, this.machineId)
                );
              }
            })
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }

        // System Facts, Version Update & Storage Card (Network Proxy lives under Agent Providers)
        Column() {
          Row({ space: 8 }) {
            Text(L('Name'))
              .fontSize(15)
              .fontColor(this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary)
              .layoutWeight(1)
            Text(this.mustMachine().name)
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .opacity(this.mustMachine().online ? 1 : 0.55)
          .onClick(() => {
            if (this.mustMachine().online) {
              triggerLightHaptic();
              AppStore.instance.pushRoute(
                createRouteEntry('EnvironmentName', this.machineId, this.machineId)
              );
            }
          })

          if (formatPlatformLabel(this.mustMachine().platform).length > 0) {
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })
            Row() {
              Text(L('Operating System'))
                .fontSize(15)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Text(formatPlatformLabel(this.mustMachine().platform))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          }

          if (this.mustMachine().version.length > 0) {
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })
            Row({ space: 8 }) {
              Row({ space: 7 }) {
                HermeshMarkView({
                  sizeVp: 16,
                  isDark: this.palette.isDark,
                })
                Text('Hermesh')
                  .fontSize(15)
                  .fontColor(this.palette.ink)
              }
              .layoutWeight(1)

              Text(this.mustMachine().version)
                .fontFamily('monospace')
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .fontFeature('"tnum" 1')

              if (this.getDetail() !== null && this.getDetail()!.updatePhase.length > 0) {
                Row({ space: 5 }) {
                  LoadingProgress()
                    .width(14)
                    .height(14)
                    .color(this.palette.inkSecondary)
                  Text(
                    this.getDetail()!.updatePhase === 'waiting'
                      ? L('Waiting for Idle…')
                      : L('Updating…')
                  )
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                }
              } else if (this.hasDaemonUpdate(this.mustMachine(), this.getDetail())) {
                Button(L('Update'))
                  .height(30)
                  .padding({ left: 13, right: 13 })
                  .fontSize(12.5)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(15)
                  .onClick(() => {
                    triggerLightHaptic();
                    if (this.canRemoteUpdateDaemon(this.mustMachine(), this.getDetail())) {
                      this.showUpdateConfirm = true;
                    } else {
                      this.showManualUpdateHelp = true;
                    }
                  })
              }
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 10, bottom: 10 })
          }

          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 16 })

          Row({ space: 8 }) {
            Text(L('Storage'))
              .fontSize(15)
              .fontColor(this.mustMachine().online ? this.palette.ink : this.palette.inkTertiary)
              .layoutWeight(1)
            if (this.storageSummary(this.mustMachine()).length > 0) {
              Text(this.storageSummary(this.mustMachine()))
                .fontSize(13.5)
                .fontColor(
                  isStorageCleanupRunning(this.cachedStorage?.cleanup ?? null)
                    ? this.palette.brandAccent
                    : this.palette.inkSecondary
                )
                .fontFeature('"tnum" 1')
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .opacity(this.mustMachine().online ? 1 : 0.55)
          .onClick(() => {
            if (this.mustMachine().online) {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('Storage', this.machineId, this.machineId));
            }
          })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        // Remove Action
        Column({ space: 10 }) {
          Button(L('Remove…'))
            .width('100%')
            .height(46)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(14)
            .onClick(() => {
              triggerLightHaptic();
              this.showRemoveConfirm = true;
            })

          if (this.findTrustedDevice() !== null) {
            Text(
              L(
                '“%@” is also your trusted device: removing it removes the device too.',
                this.mustMachine().name
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 32 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderReconnectModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showReconnectHelp = false;
        })

      Column({ space: 14 }) {
        Row() {
          Text(L('How to Reconnect'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.showReconnectHelp = false;
          })
        }
        .width('100%')

        Text(
          L(
            'If Remote Control is off on that computer, turn it on there in Settings › Remote Control. Otherwise, make sure it’s on and online, then run this there:'
          )
        )
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .width('100%')

        Row({ space: 8 }) {
          Text('hermeshd status')
            .fontFamily('monospace')
            .fontSize(13.5)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          Row({ space: 4 }) {
            HermeshSymbol({
              name: 'doc.on.doc',
              sizeVp: 13,
              color: this.palette.brandAccent,
            })
            Text(L('Copy'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.brandAccent)
          }
          .onClick(() => {
            triggerLightHaptic();
            copyTextToClipboard('hermeshd status');
            AppStore.instance.showToast(L('Copied'));
          })
        }
        .width('100%')
        .padding(12)
        .backgroundColor(this.palette.surfaceCode)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        if (this.mustMachine().unreachableError.length > 0) {
          Column({ space: 6 }) {
            Row({ space: 6 }) {
              HermeshSymbol({
                name: this.showReconnectDetails ? 'chevron.down' : 'chevron.right',
                sizeVp: 13,
                color: this.palette.inkSecondary,
              })
              Text(L('Details'))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
              Blank()
            }
            .width('100%')
            .padding({ top: 2, bottom: 2 })
            .onClick(() => {
              triggerLightHaptic();
              this.showReconnectDetails = !this.showReconnectDetails;
            })

            if (this.showReconnectDetails) {
              Text(this.mustMachine().unreachableError)
                .fontFamily('monospace')
                .fontSize(11.5)
                .fontColor(this.palette.inkSecondary)
                .width('100%')
                .padding(10)
                .backgroundColor(this.palette.surfaceElevated)
                .borderRadius(10)
            }
          }
          .width('100%')
        }
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderManualUpdateModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showManualUpdateHelp = false;
        })

      Column({ space: 14 }) {
        Row() {
          Text(L('Update Hermesh'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.showManualUpdateHelp = false;
          })
        }
        .width('100%')

        Text(L('On %@, run the install command again:', this.mustMachine().name))
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .width('100%')

        Row({ space: 8 }) {
          Text(manualUpdateCommandForPlatform(this.mustMachine().platform))
            .fontFamily('monospace')
            .fontSize(12.5)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          Row({ space: 4 }) {
            HermeshSymbol({
              name: 'doc.on.doc',
              sizeVp: 13,
              color: this.palette.brandAccent,
            })
            Text(L('Copy'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.brandAccent)
          }
          .onClick(() => {
            triggerLightHaptic();
            copyTextToClipboard(manualUpdateCommandForPlatform(this.mustMachine().platform));
            AppStore.instance.showToast(L('Copied'));
          })
        }
        .width('100%')
        .padding(12)
        .backgroundColor(this.palette.surfaceCode)
        .borderRadius(12)
        .border({ width: 0.5, color: this.palette.borderSubtle })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderUpdateConfirmModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showUpdateConfirm = false;
        })

      Column({ space: 12 }) {
        Text(
          this.mustMachine().runningSessions > 0
            ? L('%lld tasks are running on “%@”', this.mustMachine().runningSessions, this.mustMachine().name)
            : L('Update Hermesh on “%@”?', this.mustMachine().name)
        )
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .fontFeature('"tnum" 1')
          .textAlign(TextAlign.Center)

        Text(
          this.mustMachine().runningSessions > 0
            ? L(
                '“Update When Idle” waits for active tasks to finish before restarting. “Interrupt and Update Now” stops active turns (keeping session history) and updates immediately.'
              )
            : this.availableDaemonVersion(this.mustMachine(), this.getDetail()).length > 0
              ? L(
                  '“%@” will update to Hermesh %@ and restart briefly.',
                  this.mustMachine().name,
                  this.availableDaemonVersion(this.mustMachine(), this.getDetail())
                )
              : L('“%@” will update to the latest release and restart briefly.', this.mustMachine().name)
        )
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        if (this.mustMachine().runningSessions > 0) {
          Button(L('Update When Idle'))
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              this.runDaemonUpdate(true);
            })
          Button(L('Interrupt and Update Now'))
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(14)
            .onClick(() => {
              this.runDaemonUpdate(false);
            })
        } else {
          Button(L('Update'))
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              this.runDaemonUpdate(false);
            })
        }

        Button(L('Cancel'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .onClick(() => {
            this.showUpdateConfirm = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderRemoveConfirmModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showRemoveConfirm = false;
        })

      Column({ space: 12 }) {
        Text(this.removeAlertTitle(this.mustMachine()))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(this.removeAlertBody(this.mustMachine(), this.getDetail()))
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        if (this.machineHasHerData(this.mustMachine(), this.getDetail()) && this.mustMachine().online) {
          Button(L('Remove, Keep Her’s Data'))
            .width('100%')
            .height(42)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.danger)
            .borderRadius(10)
            .onClick(() => {
              this.runRemoveEnvironment(false);
            })
          Button(L('Remove and Erase Her’s Data'))
            .width('100%')
            .height(42)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.runRemoveEnvironment(true);
            })
        } else {
          Button(L('Remove'))
            .width('100%')
            .height(42)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(10)
            .onClick(() => {
              this.runRemoveEnvironment(false);
            })
        }

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showRemoveConfirm = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 3. Rename Environment (`EnvironmentName`) ---

@Component
struct EnvironmentNameRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State draftName: string = '';
  @State saving: boolean = false;

  aboutToAppear(): void {
    const m: MachineDto | null = this.findMachine();
    this.draftName = m !== null ? m.name : '';
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private normalized(): string {
    return this.draftName.trim().replace(/\s+/g, ' ');
  }

  private canSave(): boolean {
    const n: string = this.normalized();
    const m: MachineDto | null = this.findMachine();
    if (this.saving || m === null || n.length === 0 || n.includes('/') || n.length > 64) return false;
    return n !== m.name;
  }

  private commitSave(): void {
    if (!this.canSave()) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.saving = true;
    AppStore.instance.expectInAppSigning();
    eng
      .renameMachine(this.machineId, this.normalized())
      .then(() => {
        AppStore.instance.popRoute();
      })
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.saving = false;
      });
  }

  build() {
    Column() {
      EnvRouteHeaderBar({
        title: L('Name'),
        forceBack: true,
        trailingText: L('Save'),
        trailingFilled: true,
        trailingDisabled: !this.canSave(),
        palette: this.palette,
        onTrailingClick: () => {
          this.commitSave();
        },
      })

      Column({ space: 10 }) {
        Column() {
          TextInput({ text: this.draftName, placeholder: L('Name') })
            .height(50)
            .fontSize(15)
            .fontColor(this.palette.ink)
            .backgroundColor(Color.Transparent)
            .padding({ left: 16, right: 16 })
            .onChange((v: string) => {
              this.draftName = v;
            })
            .onSubmit(() => {
              this.commitSave();
            })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        Text(L('Agents find projects as “name/project” and will see the new name. Names can’t contain /.'))
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4 })
          .width('100%')
      }
      .width('100%')
      .padding(16)
    }
    .width('100%')
    .height('100%')
  }
}

// --- 4. Her on Environment (`EnvironmentHer`) ---

@Component
struct EnvironmentHerRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State busy: boolean = false;
  @State showTurnOffModal: boolean = false;
  @State showEraseModal: boolean = false;

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private mustMachine(): MachineDto {
    return this.findMachine()!;
  }

  private getDetail(): MachineDetailDto | null {
    const eng = AppStore.instance.getEngine();
    return eng !== null ? eng.getMachineDetail(this.machineId) : null;
  }

  private herFooterExplanation(): string {
    const m: MachineDto | null = this.findMachine();
    const detail: MachineDetailDto | null = this.getDetail();
    if (detail !== null && detail.herUnsupported.length > 0) {
      if (detail.herUnsupported === 'windows') {
        return L('Update Hermesh on this PC to run Her');
      }
      return L('Can’t run Her: %@', detail.herUnsupported);
    }
    if (m !== null && m.herEnabled) {
      return L(
        'Her’s assistants, conversations and settings are kept in this environment. Turning Her off asks whether to keep them for next time or erase them. Turning Her on or off requires Face ID.'
      );
    }
    return L(
      'Her’s assistants, conversations and settings will be kept in this environment. Her can use all your computers: start coding agents in any project, read their sessions and answer them. This doesn’t expire. Turn Her off to end it. Turning Her on requires Face ID.'
    );
  }

  private enableHer(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    this.busy = true;
    AppStore.instance.expectInAppSigning();
    eng.her
      .enableHerOnMachine(this.machineId)
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.busy = false;
      });
  }

  private disableHer(erase: boolean, wasAlreadyOff: boolean): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.busy) return;
    const machineName: string = this.findMachine()?.name ?? '';
    this.busy = true;
    this.showTurnOffModal = false;
    this.showEraseModal = false;
    AppStore.instance.expectInAppSigning();
    eng.her
      .disableHerOnMachine(this.machineId, erase)
      .then(() => {
        if (machineName.length > 0) {
          if (wasAlreadyOff && erase) {
            AppStore.instance.showToast(L('Her’s data on %@ is erased', machineName));
          } else if (erase) {
            AppStore.instance.showToast(
              L('Her is off on %@, and her data is erased', machineName)
            );
          } else {
            AppStore.instance.showToast(L('Her is off on %@', machineName));
          }
        }
      })
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.busy = false;
      });
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: 'Her',
          forceBack: true,
          palette: this.palette,
        })

        if (this.findMachine() !== null) {
          this.renderContent()
        }
      }
      .width('100%')
      .height('100%')

      if (this.showTurnOffModal && this.findMachine() !== null) {
        this.renderTurnOffDialog()
      }

      if (this.showEraseModal && this.findMachine() !== null) {
        this.renderEraseDialog()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderContent() {
    Scroll() {
      Column({ space: 16 }) {
        Column({ space: 10 }) {
          Row() {
            Text(L('Run Her in This Environment'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)

            Toggle({ type: ToggleType.Switch, isOn: this.mustMachine().herEnabled })
              .selectedColor(this.palette.brandAccent)
              .enabled(
                !this.busy &&
                  this.mustMachine().online &&
                  (this.mustMachine().herEnabled ||
                    this.getDetail() === null ||
                    this.getDetail()!.herUnsupported.length === 0)
              )
              .onChange((isOn: boolean) => {
                const m: MachineDto | null = this.findMachine();
                if (m === null || isOn === m.herEnabled) return;
                if (isOn) {
                  this.enableHer();
                } else {
                  this.showTurnOffModal = true;
                }
              })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 10, bottom: 10 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(this.herFooterExplanation())
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        if (this.mustMachine().herEnabled) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'bubble.left',
              sizeVp: 17,
              color: '#FFFFFF',
            })
            Text(L('Go to Her Chat'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .width('100%')
          .height(46)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(14)
          .onClick(() => {
            triggerLightHaptic();
            const eng = AppStore.instance.getEngine();
            if (eng !== null) {
              eng.her.selectMachine(this.machineId);
            }
            AppStore.instance.closeAccountSettings();
            AppStore.instance.openRoot('Her');
          })
        }

        if (
          !this.mustMachine().herEnabled &&
          this.getDetail() !== null &&
          this.getDetail()!.herHasData &&
          this.mustMachine().online
        ) {
          Column({ space: 8 }) {
            Button(L('Erase Her’s Data…'))
              .width('100%')
              .height(46)
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.dangerSoft)
              .fontColor(this.palette.danger)
              .borderRadius(14)
              .onClick(() => {
                triggerLightHaptic();
                this.showEraseModal = true;
              })

            Text(
              L('Her is off. Her’s data is still on this machine; turned on again, she carries on.')
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }
      }
      .width('100%')
      .padding(16)
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderTurnOffDialog() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showTurnOffModal = false;
        })

      Column({ space: 12 }) {
        Text(L('Turn off Her on “%@”?', this.mustMachine().name))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'Her stops there and can no longer use your computers. Kept, her data stays, and she carries on when you turn her on again. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins on %@, and can’t be undone.',
            this.mustMachine().name
          )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('Turn Off, Keep Her Data'))
          .width('100%')
          .height(44)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.disableHer(false, false);
          })

        Button(L('Turn Off and Erase Her Data'))
          .width('100%')
          .height(44)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.disableHer(true, false);
          })

        Button(L('Cancel'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .onClick(() => {
            this.showTurnOffModal = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderEraseDialog() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showEraseModal = false;
        })

      Column({ space: 12 }) {
        Text(L('Erase Her’s data on “%@”?', this.mustMachine().name))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'Her’s assistants, conversations, memory, routines, files, connectors and model logins on %@ are deleted. This can’t be undone.',
            this.mustMachine().name
          )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('Erase'))
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            this.disableHer(true, true);
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showEraseModal = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 5. Remote Desktop (`RemoteDesktop`) ---

@Component
struct RemoteDesktopRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private mustMachine(): MachineDto {
    return this.findMachine()!;
  }

  private permissionFooterText(m: MachineDto): string {
    if (
      m.screenError === 'screen_recording' ||
      (m.screenError.length === 0 &&
        m.platform.startsWith('darwin') &&
        m.screenAvailable &&
        !m.screenCanControl)
    ) {
      return L('Grant Screen Recording on “%@” to view and control its screen.', m.name);
    }
    if (m.screenError === 'consent') {
      return L(
        '“%@” is waiting for desktop permission at its screen (or run “hermeshd screen allow”).',
        m.name
      );
    }
    return '';
  }

  build() {
    Column() {
      EnvRouteHeaderBar({
        title: L('Remote Desktop'),
        forceBack: true,
        palette: this.palette,
      })

      if (this.findMachine() !== null) {
        this.renderBody()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderBody() {
    Scroll() {
      Column({ space: 16 }) {
        if (this.mustMachine().screenViewer.length > 0) {
          Row({ space: 10 }) {
            HermeshSymbol({
              name: 'display',
              sizeVp: 17,
              color: this.palette.success,
            })
            Text(L('%@ is controlling this screen', this.mustMachine().screenViewer))
              .fontSize(13.5)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .backgroundColor(this.palette.successSoft)
          .borderRadius(18)
        }

        Column({ space: 8 }) {
          Row() {
            Text(L('Allow Remote Desktop'))
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .layoutWeight(1)

            Toggle({ type: ToggleType.Switch, isOn: !this.mustMachine().screenOff })
              .selectedColor(this.palette.brandAccent)
              .enabled(this.mustMachine().online)
              .onChange((isOn: boolean) => {
                const m: MachineDto | null = this.findMachine();
                if (m === null || isOn === !m.screenOff) return;
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  eng.setRemoteDesktopPolicy(m.machineId, isOn).catch((e: Error) => {
                    AppStore.instance.showProblem(e.message);
                  });
                }
              })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 10, bottom: 10 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(
            L(
              'Let your trusted devices see and operate this environment’s screen over an end-to-end encrypted connection.'
            )
          )
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        if (!this.mustMachine().screenOff) {
          Column({ space: 8 }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'display',
                sizeVp: 17,
                color: '#FFFFFF',
              })
              Text(L('Open Remote Desktop'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor('#FFFFFF')
            }
            .width('100%')
            .height(46)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(this.palette.brandAccent)
            .borderRadius(14)
            .enabled(this.mustMachine().online)
            .opacity(this.mustMachine().online ? 1 : 0.45)
            .onClick(() => {
              const m: MachineDto | null = this.findMachine();
              if (m !== null && m.online) {
                triggerLightHaptic();
                launchRemoteDesktopForMachine(m);
              }
            })

            if (this.permissionFooterText(this.mustMachine()).length > 0) {
              Text(this.permissionFooterText(this.mustMachine()))
                .fontSize(12.5)
                .fontColor(this.palette.indicatorOrange)
                .padding({ left: 4, right: 4 })
                .width('100%')
            }
          }
          .width('100%')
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

// --- 6. Agent Providers List (`Providers`) ---

@Component
struct ProvidersRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State checking: boolean = false;
  @State installConfirmAgent: string = '';
  @State maintainingAgent: string = '';
  @State cancellingAgent: string = '';

  aboutToAppear(): void {
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng.checkMachineAgents(this.machineId, false, true).catch(() => {});
    }
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private getDetail(): MachineDetailDto | null {
    const eng = AppStore.instance.getEngine();
    return eng !== null ? eng.getMachineDetail(this.machineId) : null;
  }

  private findProvider(detail: MachineDetailDto | null, name: string): MachineProviderDetailDto | null {
    if (detail === null) return null;
    for (let i = 0; i < detail.providers.length; i++) {
      if (detail.providers[i].name === name) return detail.providers[i];
    }
    return null;
  }

  private installedList(detail: MachineDetailDto | null): Array<MachineProviderDetailDto> {
    const out: Array<MachineProviderDetailDto> = [];
    if (detail === null) return out;
    for (let i = 0; i < detail.providers.length; i++) {
      if (detail.providers[i].available) out.push(detail.providers[i]);
    }
    out.sort((a: MachineProviderDetailDto, b: MachineProviderDetailDto) => {
      const loginDiff: number = (a.loggedIn ? 0 : 1) - (b.loggedIn ? 0 : 1);
      if (loginDiff !== 0) return loginDiff;
      const rankDiff: number = providerPriorityRank(a.name) - providerPriorityRank(b.name);
      if (rankDiff !== 0) return rankDiff;
      return a.title.localeCompare(b.title);
    });
    return out;
  }

  private troubledList(detail: MachineDetailDto | null): Array<MachineProviderDetailDto> {
    const out: Array<MachineProviderDetailDto> = [];
    if (detail === null) return out;
    for (let i = 0; i < detail.providers.length; i++) {
      const p: MachineProviderDetailDto = detail.providers[i];
      if (!p.available && !p.checking && p.problemKind.length > 0 && p.problemKind !== 'not_found') {
        out.push(p);
      }
    }
    return out;
  }

  private checkingList(detail: MachineDetailDto | null): Array<MachineProviderDetailDto> {
    const out: Array<MachineProviderDetailDto> = [];
    if (detail === null) return out;
    for (let i = 0; i < detail.providers.length; i++) {
      const p: MachineProviderDetailDto = detail.providers[i];
      if (p.checking && !p.available) {
        out.push(p);
      }
    }
    return out;
  }

  private notInstalledIds(
    m: MachineDto | null,
    detail: MachineDetailDto | null
  ): Array<string> {
    const seen: Array<string> = [];
    const installed: Array<MachineProviderDetailDto> = this.installedList(detail);
    const troubled: Array<MachineProviderDetailDto> = this.troubledList(detail);
    const checking: Array<MachineProviderDetailDto> = this.checkingList(detail);
    for (let i = 0; i < installed.length; i++) seen.push(installed[i].name);
    for (let i = 0; i < troubled.length; i++) seen.push(troubled[i].name);
    for (let i = 0; i < checking.length; i++) seen.push(checking[i].name);
    const managedOut: Array<string> = [];
    const externalOut: Array<string> = [];
    for (let i = 0; i < ALL_CODING_AGENT_IDS.length; i++) {
      const id: string = ALL_CODING_AGENT_IDS[i];
      if (!seen.includes(id)) {
        if (canManageProviderOnMachine(id, m, detail)) {
          managedOut.push(id);
        } else {
          externalOut.push(id);
        }
      }
    }
    const out: Array<string> = [];
    for (let i = 0; i < managedOut.length; i++) out.push(managedOut[i]);
    for (let i = 0; i < externalOut.length; i++) out.push(externalOut[i]);
    return out;
  }

  private hasOperationsHistory(detail: MachineDetailDto | null): boolean {
    if (detail === null) return false;
    for (let i = 0; i < detail.providers.length; i++) {
      const p: MachineProviderDetailDto = detail.providers[i];
      if (p.activeOperationAction.length > 0 || p.activeOperationPhase.length > 0) {
        return true;
      }
    }
    return false;
  }

  private openAgentDetail(providerName: string): void {
    const r: AppRouteEntry = createRouteEntry('MachineAgent', providerName, this.machineId);
    r.providerId = providerName;
    AppStore.instance.pushRoute(r);
  }

  private runMaintain(provider: string, action: string): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.maintainingAgent.length > 0) return;
    const detail: MachineDetailDto | null = this.getDetail();
    const p: MachineProviderDetailDto | null = this.findProvider(detail, provider);
    const reqId: string = nextProviderOpRequestId(this.machineId, provider);
    this.maintainingAgent = provider;
    this.installConfirmAgent = '';
    AppStore.instance.expectInAppSigning();
    eng
      .maintainAgentProvider(
        this.machineId,
        provider,
        action,
        reqId,
        p !== null ? p.managedVersion : '',
        p !== null ? p.targetVersion : ''
      )
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.maintainingAgent = '';
      });
  }

  private cancelActiveOp(provider: string): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.cancellingAgent.length > 0) return;
    const detail: MachineDetailDto | null = this.getDetail();
    const p: MachineProviderDetailDto | null = this.findProvider(detail, provider);
    const reqId: string = getLastProviderOpRequestId(this.machineId, provider);
    this.cancellingAgent = provider;
    AppStore.instance.expectInAppSigning();
    eng
      .maintainAgentProvider(
        this.machineId,
        provider,
        'cancel',
        reqId,
        p !== null ? p.managedVersion : '',
        p !== null ? p.targetVersion : ''
      )
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.cancellingAgent = '';
      });
  }

  private proxyBadgeForProvider(p: MachineProviderDetailDto): string {
    if (p.proxyOverride === null || p.proxyOverride.mode.length === 0) return '';
    if (p.proxyOverride.mode === 'direct') return L('Always Direct');
    if (p.proxyOverride.mode === 'custom') {
      const ep: string = shortProxyEndpoint(p.proxyOverride.url);
      return ep.length > 0 ? ep : L('Custom Proxy');
    }
    return '';
  }

  private countProxyExceptions(detail: MachineDetailDto | null): number {
    if (detail === null) return 0;
    let count: number = 0;
    for (let i = 0; i < detail.providers.length; i++) {
      const ov: NetworkProxyViewDto | null = detail.providers[i].proxyOverride;
      if (ov !== null && ov.mode.length > 0) {
        count += 1;
      }
    }
    return count;
  }

  private networkSummary(m: MachineDto, detail: MachineDetailDto | null): string {
    if (!m.online) return '—';
    const exCount: number = this.countProxyExceptions(detail);
    const tail: string = exCount > 0 ? ` · ${L('%lld exceptions', exCount)}` : '';
    if (m.proxyMode === 'direct') return `${L('Direct')}${tail}`;
    if (m.proxyMode === 'custom') {
      const ep: string = shortProxyEndpoint(m.proxyUrl);
      return `${ep.length > 0 ? ep : L('Proxy')}${tail}`;
    }
    if (m.detectedSystemProxy.length > 0) {
      return `${L('System')} (${shortProxyEndpoint(m.detectedSystemProxy)})${tail}`;
    }
    return `${L('System')}${tail}`;
  }

  private notInstalledSubtitle(
    agentId: string,
    canManage: boolean,
    p: MachineProviderDetailDto | null
  ): string {
    if (p !== null && isProviderOpActive(p.activeOperationPhase)) {
      return p.activeOperationDetail.length > 0 ? p.activeOperationDetail : L('Running installer');
    }
    if (
      p !== null &&
      (p.activeOperationPhase === 'failed' || p.activeOperationPhase === 'interrupted') &&
      p.activeOperationDetail.length > 0
    ) {
      return p.activeOperationDetail;
    }
    if (canManage) {
      return `npm · ${providerPackageSpecText(agentId, p)}`;
    }
    return L('Not installed');
  }

  @Builder
  renderProviderRowContextMenu(providerName: string) {
    Menu() {
      if (this.findProvider(this.getDetail(), providerName) !== null) {
        MenuItem({
          content: this.findProvider(this.getDetail(), providerName)!.disabled
            ? L('Enable')
            : L('Disable'),
        })
          .enabled(this.findMachine()?.online === true)
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(
              this.getDetail(),
              providerName
            );
            const eng = AppStore.instance.getEngine();
            if (p !== null && eng !== null && this.findMachine()?.online === true) {
              triggerLightHaptic();
              eng
                .setProviderEnabled(this.machineId, p.name, p.disabled)
                .catch((e: Error) => {
                  AppStore.instance.showProblem(e.message);
                });
            }
          })
      }
    }
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: L('Agent Providers'),
          forceBack: true,
          trailingText: L('Check Again'),
          trailingDisabled: this.checking || this.findMachine()?.online !== true,
          palette: this.palette,
          onTrailingClick: () => {
            const eng = AppStore.instance.getEngine();
            if (eng !== null) {
              this.checking = true;
              eng
                .checkMachineAgents(this.machineId, false, true)
                .catch(() => {})
                .finally(() => {
                  this.checking = false;
                });
            }
          },
        })

        this.renderProvidersScroll()
      }
      .width('100%')
      .height('100%')

      if (this.installConfirmAgent.length > 0) {
        this.renderInstallModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderProvidersScroll() {
    Scroll() {
      Column({ space: 16 }) {
        // Installed, Troubled & Checking Agents Card
        Column() {
          ForEach(
            this.installedList(this.getDetail()),
            (p: MachineProviderDetailDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 58 })
                }
                Row({ space: 12 }) {
                  Stack() {
                    AgentLogoView({
                      agentId: p.name,
                      sizeVp: 30,
                      isDark: this.palette.isDark,
                    })
                  }
                  .opacity(p.disabled ? 0.45 : 1)

                  Column({ space: 2 }) {
                    Text(p.title)
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(p.disabled ? this.palette.inkSecondary : this.palette.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })

                    Row({ space: 4 }) {
                      if (p.version.length > 0) {
                        Text(p.version)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')
                      }
                      if (
                        !p.disabled &&
                        p.managedVersion.length > 0 &&
                        isNewerReleaseVersion(p.targetVersion, p.managedVersion)
                      ) {
                        Text(
                          `${p.version.length > 0 ? '· ' : ''}${L('Update %@ available', p.targetVersion)}`
                        )
                          .fontSize(11.5)
                          .fontColor(this.palette.brandAccent)
                          .fontFeature('"tnum" 1')
                      }
                      if (this.proxyBadgeForProvider(p).length > 0) {
                        if (
                          p.proxyOverride !== null &&
                          p.proxyOverride.mode === 'custom' &&
                          shortProxyEndpoint(p.proxyOverride.url).length > 0
                        ) {
                          Text(`· ${shortProxyEndpoint(p.proxyOverride.url)}`)
                            .fontFamily('monospace')
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                        } else {
                          Text(`· ${this.proxyBadgeForProvider(p)}`)
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                        }
                      }
                    }
                    .width('100%')
                    .clip(true)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  if (!p.disabled && isProviderOpActive(p.activeOperationPhase)) {
                    Row({ space: 6 }) {
                      if (this.findMachine()?.online === true) {
                        LoadingProgress()
                          .width(15)
                          .height(15)
                          .color(this.palette.inkSecondary)
                      }
                      Text(
                        this.findMachine()?.online === true
                          ? providerPhaseText(p.activeOperationPhase)
                          : L('Offline')
                      )
                        .fontSize(12)
                        .fontColor(this.palette.inkSecondary)

                      if (
                        this.findMachine()?.online === true &&
                        (p.activeOperationPhase === 'preflight' || p.activeOperationPhase === 'waiting')
                      ) {
                        Button(L('Cancel'))
                          .height(28)
                          .padding({ left: 12, right: 12 })
                          .fontSize(11.5)
                          .fontWeight(FontWeight.Medium)
                          .backgroundColor(this.palette.surfaceElevated)
                          .fontColor(this.palette.ink)
                          .borderRadius(14)
                          .enabled(this.cancellingAgent.length === 0)
                          .onClick(() => {
                            triggerLightHaptic();
                            this.cancelActiveOp(p.name);
                          })
                      }
                    }
                  } else if (
                    !p.disabled &&
                    p.managedVersion.length > 0 &&
                    isNewerReleaseVersion(p.targetVersion, p.managedVersion)
                  ) {
                    Button(L('Update'))
                      .height(28)
                      .padding({ left: 12, right: 12 })
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .backgroundColor(this.palette.brandAccent)
                      .fontColor('#FFFFFF')
                      .borderRadius(14)
                      .enabled(this.findMachine()?.online === true && this.maintainingAgent.length === 0)
                      .onClick(() => {
                        triggerLightHaptic();
                        this.runMaintain(p.name, 'update');
                      })
                  } else {
                    Text(
                      p.disabled
                        ? L('Disabled')
                        : p.loggedIn
                          ? L('Signed in')
                          : L('Not signed in')
                    )
                      .fontSize(13)
                      .fontColor(
                        p.disabled || p.loggedIn
                          ? this.palette.inkSecondary
                          : this.palette.indicatorOrange
                      )
                  }

                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 52 })
                .padding({ left: 16, right: 16, top: 10, bottom: 10 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.openAgentDetail(p.name);
                })
                .bindContextMenu(this.renderProviderRowContextMenu(p.name), ResponseType.LongPress)
              }
            },
            (p: MachineProviderDetailDto) =>
              `inst-${p.name}-${p.disabled}-${p.loggedIn}-${p.version}-${p.targetVersion}-${p.activeOperationPhase}-${this.proxyBadgeForProvider(p)}-${this.palette.isDark}`
          )

          ForEach(
            this.troubledList(this.getDetail()),
            (p: MachineProviderDetailDto, idx: number) => {
              Column() {
                if (this.installedList(this.getDetail()).length > 0 || idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 58 })
                }
                Row({ space: 12 }) {
                  AgentLogoView({
                    agentId: p.name,
                    sizeVp: 30,
                    isDark: this.palette.isDark,
                  })

                  Text(p.title)
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)

                  Text(p.problemKind === 'app_without_cli' ? L('Needs CLI') : L('Cannot run'))
                    .fontSize(13)
                    .fontColor(this.palette.indicatorOrange)

                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 11, bottom: 11 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.openAgentDetail(p.name);
                })
              }
            },
            (p: MachineProviderDetailDto) => `trb-${p.name}-${p.problemKind}-${this.palette.isDark}`
          )

          ForEach(
            this.checkingList(this.getDetail()),
            (p: MachineProviderDetailDto, idx: number) => {
              Column() {
                if (
                  this.installedList(this.getDetail()).length > 0 ||
                  this.troubledList(this.getDetail()).length > 0 ||
                  idx > 0
                ) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 58 })
                }
                Row({ space: 12 }) {
                  AgentLogoView({
                    agentId: p.name,
                    sizeVp: 30,
                    isDark: this.palette.isDark,
                  })
                  Text(p.title)
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  LoadingProgress()
                    .width(16)
                    .height(16)
                    .color(this.palette.inkSecondary)
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 11, bottom: 11 })
              }
            },
            (p: MachineProviderDetailDto) => `chk-${p.name}-${this.palette.isDark}`
          )

          if (
            this.installedList(this.getDetail()).length === 0 &&
            this.troubledList(this.getDetail()).length === 0 &&
            this.checkingList(this.getDetail()).length === 0
          ) {
            Text(L('No agent provider found here.'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
              .padding(16)
              .width('100%')
          }
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        Text(L('Hermesh runs them on the command line as you do, never reading API keys or tokens.'))
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .padding({ left: 4, right: 4 })
          .width('100%')

        // Not Installed Agents Card
        if (this.notInstalledIds(this.findMachine(), this.getDetail()).length > 0) {
          Column({ space: 8 }) {
            Text(L('Not Installed'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            Column() {
              ForEach(
                this.notInstalledIds(this.findMachine(), this.getDetail()),
                (agentId: string, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 58 })
                    }
                    this.renderNotInstalledRow(agentId)
                  }
                },
                (agentId: string) => {
                  const p: MachineProviderDetailDto | null = this.findProvider(
                    this.getDetail(),
                    agentId
                  );
                  return `miss-${agentId}-${this.maintainingAgent}-${this.cancellingAgent}-${p?.activeOperationPhase ?? ''}-${p?.targetVersion ?? ''}-${this.palette.isDark}`;
                }
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            if (isRootMaintenanceDisabledOnDetail(this.getDetail())) {
              Text(
                L(
                  'Hermesh runs as root in this environment, so remote tool installation is off. Install one in a terminal or reinstall Hermesh for a non-root user (--user), then Check Again.'
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
                .width('100%')
            }
          }
          .width('100%')
        }

        // Provider Activity History (shown ONLY when operations exist) & Network Proxy Links
        Column() {
          if (this.hasOperationsHistory(this.getDetail())) {
            Row({ space: 12 }) {
              HermeshSymbol({
                name: 'clock.arrow.circlepath',
                sizeVp: 18,
                color: this.palette.ink,
              })
              Text(L('Installation and Update Activity'))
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
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .onClick(() => {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('ProviderHistory', this.machineId, this.machineId));
            })

            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 46 })
          }

          Row({ space: 12 }) {
            HermeshSymbol({
              name: 'globe',
              sizeVp: 18,
              color:
                this.findMachine()?.online === true ? this.palette.ink : this.palette.inkTertiary,
            })
            Text(L('Network Proxy'))
              .fontSize(15)
              .fontColor(
                this.findMachine()?.online === true ? this.palette.ink : this.palette.inkTertiary
              )
              .layoutWeight(1)
            Text(
              this.findMachine() !== null
                ? this.networkSummary(this.findMachine()!, this.getDetail())
                : '—'
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .fontFeature('"tnum" 1')
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            HermeshSymbol({
              name: 'chevron.right',
              sizeVp: 14,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .opacity(this.findMachine()?.online === true ? 1 : 0.55)
          .onClick(() => {
            if (this.findMachine()?.online === true) {
              triggerLightHaptic();
              AppStore.instance.pushRoute(createRouteEntry('Network', this.machineId, this.machineId));
            }
          })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 30 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderNotInstalledRow(agentId: string) {
    Row({ space: 12 }) {
      Stack() {
        AgentLogoView({
          agentId: agentId,
          sizeVp: 30,
          isDark: this.palette.isDark,
        })
      }
      .opacity(
        !canManageProviderOnMachine(agentId, this.findMachine(), this.getDetail()) &&
          !isProviderOpActive(
            this.findProvider(this.getDetail(), agentId)?.activeOperationPhase ?? ''
          )
          ? 0.5
          : 1
      )

      Column({ space: 2 }) {
        Text(codingAgentTitle(agentId))
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.palette.ink)
        if (
          canManageProviderOnMachine(agentId, this.findMachine(), this.getDetail()) &&
          !isProviderOpActive(
            this.findProvider(this.getDetail(), agentId)?.activeOperationPhase ?? ''
          ) &&
          !(
            (this.findProvider(this.getDetail(), agentId)?.activeOperationPhase === 'failed' ||
              this.findProvider(this.getDetail(), agentId)?.activeOperationPhase ===
                'interrupted') &&
            (this.findProvider(this.getDetail(), agentId)?.activeOperationDetail.length ?? 0) > 0
          )
        ) {
          Text(
            this.notInstalledSubtitle(
              agentId,
              true,
              this.findProvider(this.getDetail(), agentId)
            )
          )
            .fontFamily('monospace')
            .fontSize(11.5)
            .fontColor(this.palette.inkSecondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        } else {
          Text(
            this.notInstalledSubtitle(
              agentId,
              canManageProviderOnMachine(agentId, this.findMachine(), this.getDetail()),
              this.findProvider(this.getDetail(), agentId)
            )
          )
            .fontSize(12)
            .fontColor(
              (this.findProvider(this.getDetail(), agentId)?.activeOperationPhase === 'failed' ||
                this.findProvider(this.getDetail(), agentId)?.activeOperationPhase ===
                  'interrupted') &&
                (this.findProvider(this.getDetail(), agentId)?.activeOperationDetail.length ?? 0) >
                  0
                ? this.palette.indicatorOrange
                : this.palette.inkSecondary
            )
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (
        this.findProvider(this.getDetail(), agentId) !== null &&
        isProviderOpActive(this.findProvider(this.getDetail(), agentId)!.activeOperationPhase)
      ) {
        Row({ space: 6 }) {
          if (this.findMachine()?.online === true) {
            LoadingProgress()
              .width(14)
              .height(14)
              .color(this.palette.inkSecondary)
          }
          Text(
            this.findMachine()?.online === true
              ? providerPhaseText(this.findProvider(this.getDetail(), agentId)!.activeOperationPhase)
              : L('Offline')
          )
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)

          if (
            this.findMachine()?.online === true &&
            (this.findProvider(this.getDetail(), agentId)!.activeOperationPhase === 'preflight' ||
              this.findProvider(this.getDetail(), agentId)!.activeOperationPhase === 'waiting')
          ) {
            Button(L('Cancel'))
              .height(28)
              .padding({ left: 12, right: 12 })
              .fontSize(11.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(14)
              .enabled(this.cancellingAgent.length === 0)
              .onClick(() => {
                triggerLightHaptic();
                this.cancelActiveOp(agentId);
              })
          }
        }
      } else if (canManageProviderOnMachine(agentId, this.findMachine(), this.getDetail())) {
        Button(
          this.findProvider(this.getDetail(), agentId)?.activeOperationPhase === 'failed' ||
            this.findProvider(this.getDetail(), agentId)?.activeOperationPhase === 'interrupted'
            ? L('Retry')
            : L('Install…')
        )
          .height(30)
          .padding({ left: 13, right: 13 })
          .fontSize(12.5)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.brandAccent)
          .borderRadius(15)
          .enabled(this.findMachine()?.online === true && this.maintainingAgent.length === 0)
          .onClick(() => {
            triggerLightHaptic();
            this.installConfirmAgent = agentId;
          })
      } else if (providerInstallDocUrl(agentId).length > 0) {
        Row({ space: 4 }) {
          Text(L('How to Install'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
          HermeshSymbol({
            name: 'arrow.up.right',
            sizeVp: 11,
            color: this.palette.brandAccent,
          })
        }
        .padding({ left: 6, right: 2, top: 4, bottom: 4 })
        .onClick(() => {
          triggerLightHaptic();
          AppStore.instance.openExternalUrl(providerInstallDocUrl(agentId));
        })
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 52 })
    .padding({ left: 16, right: 16, top: 10, bottom: 10 })
  }

  @Builder
  renderInstallModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.installConfirmAgent = '';
        })

      Column({ space: 14 }) {
        Column({ space: 8 }) {
          AgentLogoView({
            agentId: this.installConfirmAgent,
            sizeVp: 56,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })

          Text(
            L(
              'Install %@ on “%@”?',
              codingAgentTitle(this.installConfirmAgent),
              this.findMachine()?.name ?? ''
            )
          )
            .fontSize(17.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .textAlign(TextAlign.Center)

          Text(
            L(
              'Installed into the default command-line directory so you can also run it directly in Terminal.'
            )
          )
            .fontSize(13)
            .fontColor(this.palette.inkSecondary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)

        Column() {
          Row() {
            Text(L('Environment'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)
            Text(this.findMachine()?.name ?? '')
              .fontSize(13.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 11, bottom: 11 })

          if (
            (this.findProvider(this.getDetail(), this.installConfirmAgent)?.account.length ?? 0) > 0
          ) {
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 14 })
            Row() {
              Text(L('Account'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
              Text(this.findProvider(this.getDetail(), this.installConfirmAgent)?.account ?? '')
                .fontFamily('monospace')
                .fontSize(13)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 11, bottom: 11 })
          }

          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 14 })
          Row({ space: 8 }) {
            Text(L('Package'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
            Blank()
            Text(
              `npm · ${providerPackageSpecText(
                this.installConfirmAgent,
                this.findProvider(this.getDetail(), this.installConfirmAgent)
              )}`
            )
              .fontFamily('monospace')
              .fontSize(12)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 11, bottom: 11 })
        }
        .width('100%')
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(14)

        Text(
          L(
            'Requires Face ID approval. After installation completes, sign in to %@ to start tasks.',
            codingAgentTitle(this.installConfirmAgent)
          )
        )
          .fontSize(12)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .width('100%')

        Button(L('Install'))
          .width('100%')
          .height(44)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .enabled(this.findMachine()?.online === true && this.maintainingAgent.length === 0)
          .onClick(() => {
            this.runMaintain(this.installConfirmAgent, 'install');
          })

        Button(L('Cancel'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .onClick(() => {
            this.installConfirmAgent = '';
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 7. Single Coding Agent Detail (`MachineAgent`) ---

@Component
struct MachineAgentRouteView {
  @Prop machineId: string = '';
  @Prop providerId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State testing: boolean = false;
  @State smokeResult: AgentSmokeTestDto | null = null;
  @State smokeError: string = '';
  @State maintaining: boolean = false;

  @State proxyMode: string = '';
  @State proxyUrl: string = '';
  @State proxyAuth: boolean = false;
  @State proxyUser: string = '';
  @State proxyPass: string = '';
  @State proxyHasPass: boolean = false;
  @State proxyBypass: Array<string> = [];
  @State bypassInput: string = '';
  @State proxyUrlInvalid: boolean = false;
  @State proxyProbing: boolean = false;
  @State proxyProbeMs: number = -1;
  @State proxyProbeErr: string = '';
  @State proxyLoaded: boolean = false;

  aboutToAppear(): void {
    this.syncProxyFromDetail();
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private getDetail(): MachineDetailDto | null {
    const eng = AppStore.instance.getEngine();
    return eng !== null ? eng.getMachineDetail(this.machineId) : null;
  }

  private findProvider(detail: MachineDetailDto | null): MachineProviderDetailDto | null {
    if (detail === null) return null;
    for (let i = 0; i < detail.providers.length; i++) {
      if (detail.providers[i].name === this.providerId) return detail.providers[i];
    }
    return null;
  }

  private mustProvider(): MachineProviderDetailDto {
    return this.findProvider(this.getDetail())!;
  }

  private hasActiveAgentSession(agentName: string): boolean {
    for (let i = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (
        s.machineId === this.machineId &&
        s.agent === agentName &&
        (s.status === 'running' || s.status === 'waiting_input')
      ) {
        return true;
      }
    }
    return false;
  }

  private submitProviderMaintenance(p: MachineProviderDetailDto, action: string): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.maintaining) return;
    const reqId: string =
      action === 'cancel'
        ? getLastProviderOpRequestId(this.machineId, p.name)
        : nextProviderOpRequestId(this.machineId, p.name);
    this.maintaining = true;
    AppStore.instance.expectInAppSigning();
    eng
      .maintainAgentProvider(this.machineId, p.name, action, reqId, p.managedVersion, p.targetVersion)
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      })
      .finally(() => {
        this.maintaining = false;
      });
  }

  private syncProxyFromDetail(): void {
    if (this.proxyLoaded) return;
    const detail: MachineDetailDto | null = this.getDetail();
    const p: MachineProviderDetailDto | null = this.findProvider(detail);
    if (p === null) return;
    this.proxyLoaded = true;
    const ov: NetworkProxyViewDto | null = p.proxyOverride;
    if (ov !== null && ov.mode.length > 0) {
      this.proxyMode = ov.mode;
      this.proxyUrl = ov.url.length > 0 ? ov.url : 'socks5://127.0.0.1:7895';
      this.proxyUser = ov.username;
      this.proxyHasPass = ov.hasPassword;
      this.proxyAuth = ov.username.length > 0 || ov.hasPassword;
      const bp: Array<string> = [];
      for (let i = 0; i < ov.bypassList.length; i++) bp.push(ov.bypassList[i]);
      this.proxyBypass = bp;
    } else {
      this.proxyMode = '';
      this.proxyUrl =
        detail !== null && detail.defaultProxy.url.length > 0
          ? detail.defaultProxy.url
          : 'socks5://127.0.0.1:7895';
    }
  }

  private saveDefaults(p: MachineProviderDetailDto, model: string, effort: string, speed: string): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    eng.setProviderDefaults(this.machineId, p.name, model, effort, speed).catch((e: Error) => {
      AppStore.instance.showProblem(e.message);
    });
  }

  private runSmokeTest(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.testing) return;
    this.testing = true;
    this.smokeResult = null;
    this.smokeError = '';
    eng
      .testAgentProvider(this.machineId, this.providerId)
      .then((res: AgentSmokeTestDto) => {
        this.smokeResult = res;
      })
      .catch((e: Error) => {
        this.smokeError = e.message;
      })
      .finally(() => {
        this.testing = false;
      });
  }

  private commitBypassInput(): void {
    if (this.bypassInput.trim().length === 0) {
      this.bypassInput = '';
      return;
    }
    this.proxyBypass = parseProxyBypassEntries(this.bypassInput, this.proxyBypass);
    this.bypassInput = '';
  }

  private removeBypassItem(item: string): void {
    const next: Array<string> = [];
    for (let i = 0; i < this.proxyBypass.length; i++) {
      if (this.proxyBypass[i] !== item) next.push(this.proxyBypass[i]);
    }
    this.proxyBypass = next;
  }

  private applyProviderProxyMode(nextMode: string): void {
    this.proxyMode = nextMode;
    this.proxyUrlInvalid = false;
    this.proxyProbeMs = -1;
    this.proxyProbeErr = '';
    if (nextMode === 'custom') return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    eng
      .setMachineOrProviderProxy(this.machineId, this.providerId, nextMode, '', '', '', false, [])
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private saveCustomProviderProxy(): void {
    this.commitBypassInput();
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.proxyUrl);
    if (!norm.ok) {
      this.proxyUrlInvalid = true;
      return;
    }
    this.proxyUrlInvalid = false;
    this.proxyUrl = norm.url;
    if (norm.hasEmbeddedAuth) {
      this.proxyAuth = true;
      if (norm.username.length > 0) this.proxyUser = norm.username;
      if (norm.password.length > 0) this.proxyPass = norm.password;
    }
    const user: string = this.proxyAuth ? this.proxyUser.trim() : '';
    const pass: string = this.proxyAuth ? this.proxyPass : '';
    const keepPass: boolean = this.proxyAuth && pass.length === 0 && this.proxyHasPass && user.length > 0;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    eng
      .setMachineOrProviderProxy(
        this.machineId,
        this.providerId,
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.proxyBypass
      )
      .then(() => {
        if (pass.length > 0) {
          this.proxyHasPass = true;
          this.proxyPass = '';
        }
      })
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private probeCustomProviderProxy(): void {
    this.commitBypassInput();
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.proxyUrl);
    if (!norm.ok) {
      this.proxyUrlInvalid = true;
      this.proxyProbeErr = L('Invalid');
      return;
    }
    this.proxyUrlInvalid = false;
    const user: string = this.proxyAuth ? this.proxyUser.trim() : '';
    const pass: string = this.proxyAuth ? this.proxyPass : '';
    const keepPass: boolean = this.proxyAuth && pass.length === 0 && this.proxyHasPass && user.length > 0;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.proxyProbing = true;
    this.proxyProbeMs = -1;
    this.proxyProbeErr = '';
    eng
      .testMachineOrProviderProxy(
        this.machineId,
        this.providerId,
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.proxyBypass
      )
      .then((res: ProxyTestResultDto) => {
        if (res.ok) {
          this.proxyProbeMs = res.millis;
        } else {
          this.proxyProbeErr = L('Unreachable');
        }
      })
      .catch(() => {
        this.proxyProbeErr = L('Unreachable');
      })
      .finally(() => {
        this.proxyProbing = false;
      });
  }

  private defaultRouteLabel(m: MachineDto | null): string {
    if (m === null) return L('System');
    if (m.proxyMode === 'direct') return L('Direct');
    if (m.proxyMode === 'custom') return shortProxyEndpoint(m.proxyUrl) || L('Proxy');
    return L('System');
  }

  private smokeResultText(): string {
    if (this.smokeError.length > 0) return this.smokeError;
    if (this.smokeResult === null) return '';
    if (this.smokeResult.ok) {
      const secs: string = (this.smokeResult.millis / 1000).toFixed(1);
      return L('Replied in %@ s: “%@”', secs, this.smokeResult.reply);
    }
    return this.smokeResult.reply.length > 0 ? this.smokeResult.reply : L('It didn’t reply.');
  }

  private selectedModelLabel(p: MachineProviderDetailDto): string {
    if (p.defaultModel.length === 0) {
      return L('Same as %@', p.title);
    }
    return p.defaultModel;
  }

  private selectedEffortLabel(p: MachineProviderDetailDto): string {
    if (p.defaultEffort.length === 0) {
      return L('Same as %@', p.title);
    }
    return effortLabelText(p.defaultEffort);
  }

  private selectedSpeedLabel(p: MachineProviderDetailDto): string {
    if (p.defaultSpeed === 'fast') return L('Fast');
    if (p.defaultSpeed === 'standard') return L('Standard');
    return L('Same as %@', p.title);
  }

  @Builder
  renderModelMenu() {
    Menu() {
      if (this.findProvider(this.getDetail()) !== null) {
        MenuItem({ content: L('Same as %@', this.mustProvider().title) })
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
            if (p !== null) {
              triggerLightHaptic();
              this.saveDefaults(p, '', p.defaultEffort, p.defaultSpeed);
            }
          })
        ForEach(
          this.mustProvider().models,
          (mod: string) => {
            MenuItem({ content: mod })
              .onClick(() => {
                const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                if (p !== null) {
                  triggerLightHaptic();
                  this.saveDefaults(p, mod, p.defaultEffort, p.defaultSpeed);
                }
              })
          },
          (mod: string) => `mod-mi-${mod}`
        )
      }
    }
  }

  @Builder
  renderEffortMenu() {
    Menu() {
      if (this.findProvider(this.getDetail()) !== null) {
        MenuItem({ content: L('Same as %@', this.mustProvider().title) })
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
            if (p !== null) {
              triggerLightHaptic();
              this.saveDefaults(p, p.defaultModel, '', p.defaultSpeed);
            }
          })
        ForEach(
          this.mustProvider().efforts,
          (eff: string) => {
            MenuItem({ content: effortLabelText(eff) })
              .onClick(() => {
                const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                if (p !== null) {
                  triggerLightHaptic();
                  this.saveDefaults(p, p.defaultModel, eff, p.defaultSpeed);
                }
              })
          },
          (eff: string) => `eff-mi-${eff}`
        )
      }
    }
  }

  @Builder
  renderSpeedMenu() {
    Menu() {
      if (this.findProvider(this.getDetail()) !== null) {
        MenuItem({ content: L('Same as %@', this.mustProvider().title) })
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
            if (p !== null) {
              triggerLightHaptic();
              this.saveDefaults(p, p.defaultModel, p.defaultEffort, '');
            }
          })
        MenuItem({ content: L('Standard') })
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
            if (p !== null) {
              triggerLightHaptic();
              this.saveDefaults(p, p.defaultModel, p.defaultEffort, 'standard');
            }
          })
        MenuItem({ content: L('Fast') })
          .onClick(() => {
            const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
            if (p !== null) {
              triggerLightHaptic();
              this.saveDefaults(p, p.defaultModel, p.defaultEffort, 'fast');
            }
          })
      }
    }
  }

  build() {
    Column() {
      EnvRouteHeaderBar({
        title: codingAgentTitle(this.providerId),
        forceBack: true,
        palette: this.palette,
      })

      if (this.findProvider(this.getDetail()) === null) {
        Column({ space: 12 }) {
          HermeshSymbol({
            name: 'questionmark.circle',
            sizeVp: 36,
            color: this.palette.inkTertiary,
          })
          Text(L('This coding agent isn’t on this machine'))
            .fontSize(14.5)
            .fontColor(this.palette.inkSecondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else {
        this.renderAgentBody()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderAgentBody() {
    Scroll() {
      Column({ space: 16 }) {
        // Hero
        Column({ space: 8 }) {
          Stack() {
            AgentLogoView({
              agentId: this.mustProvider().name,
              sizeVp: 58,
              isDark: this.palette.isDark,
              elevatedShadow: true,
            })
          }
          .opacity(this.mustProvider().disabled ? 0.45 : 1)

          Text(this.mustProvider().title)
            .fontSize(21)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)

          Text(
            `${this.findMachine()?.name ?? ''}${
              this.mustProvider().version.length > 0 ? ` · ${this.mustProvider().version}` : ''
            } · ${
              this.mustProvider().disabled
                ? L('Disabled')
                : this.mustProvider().available
                  ? this.mustProvider().loggedIn
                    ? L('Signed in')
                    : L('Not signed in')
                  : this.mustProvider().problemKind === 'app_without_cli'
                    ? L('Needs CLI')
                    : L('Cannot run')
            }`
          )
            .fontSize(13)
            .fontColor(
              !this.mustProvider().disabled &&
                (!this.mustProvider().available || !this.mustProvider().loggedIn)
                ? this.palette.indicatorOrange
                : this.palette.inkSecondary
            )
            .fontFeature('"tnum" 1')
        }
        .width('100%')
        .padding({ top: 4, bottom: 2 })
        .alignItems(HorizontalAlign.Center)

        // Enable / Disable Switch
        if (this.mustProvider().available || this.mustProvider().disabled) {
          Column({ space: 8 }) {
            Row() {
              Text(L('Use %@', this.mustProvider().title))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: !this.mustProvider().disabled })
                .selectedColor(this.palette.brandAccent)
                .enabled(this.findMachine()?.online === true)
                .onChange((isOn: boolean) => {
                  const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                  if (p === null || isOn === !p.disabled) return;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng.setProviderEnabled(this.machineId, p.name, isOn).catch((e: Error) => {
                      AppStore.instance.showProblem(e.message);
                    });
                  }
                })
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 10, bottom: 10 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              L(
                'When off, %@ hides this provider from model pickers, mesh, MCP, and CLI, and refuses new tasks.',
                this.findMachine()?.name ?? ''
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }

        // Troubled Agent Guidance
        if (!this.mustProvider().disabled && !this.mustProvider().available) {
          Column({ space: 10 }) {
            Text(
              this.mustProvider().problemKind === 'app_without_cli'
                ? L('Found the desktop app, but its command-line tool isn’t installed yet.')
                : this.mustProvider().detail.length > 0
                  ? this.mustProvider().detail
                  : L('Cannot run')
            )
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .width('100%')

            if (
              canManageProviderOnMachine(
                this.mustProvider().name,
                this.findMachine(),
                this.getDetail()
              ) &&
              this.mustProvider().managedVersion.length === 0 &&
              this.mustProvider().problemKind === 'app_without_cli'
            ) {
              Button(L('Install Command-Line Tool…'))
                .width('100%')
                .height(42)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(14)
                .enabled(
                  this.findMachine()?.online === true &&
                    !this.maintaining &&
                    !isProviderOpActive(this.mustProvider().activeOperationPhase)
                )
                .onClick(() => {
                  const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                  if (p !== null) {
                    this.submitProviderMaintenance(p, 'install');
                  }
                })
            }

            if (providerInstallDocUrl(this.mustProvider().name).length > 0) {
              Row({ space: 6 }) {
                Text(L('How to Install'))
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.brandAccent)
                HermeshSymbol({
                  name: 'arrow.up.right',
                  sizeVp: 13,
                  color: this.palette.brandAccent,
                })
              }
              .width('100%')
              .height(40)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(14)
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openExternalUrl(providerInstallDocUrl(this.mustProvider().name));
              })
            }

            Button(L('Check Again'))
              .width('100%')
              .height(40)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surfaceElevated)
              .fontColor(this.palette.ink)
              .borderRadius(14)
              .enabled(this.findMachine()?.online === true)
              .onClick(() => {
                const eng = AppStore.instance.getEngine();
                if (eng !== null) {
                  eng.checkMachineAgents(this.machineId, false, true).catch(() => {});
                }
              })
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }

        // CLI Login Hint Card
        if (!this.mustProvider().disabled && this.mustProvider().available && !this.mustProvider().loggedIn) {
          Column({ space: 10 }) {
            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'exclamationmark.triangle',
                sizeVp: 18,
                color: this.palette.indicatorOrange,
              })
              Text(L('Sign in to %@ first so Hermesh can use it.', this.mustProvider().title))
                .fontSize(14)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
            }
            .width('100%')

            if (providerLoginCommand(this.mustProvider().name).length > 0) {
              Text(
                L(
                  'On %@, run %@ in Terminal',
                  this.findMachine()?.name ?? '',
                  providerLoginCommand(this.mustProvider().name)
                )
              )
                .fontSize(13)
                .fontColor(this.palette.inkSecondary)
                .width('100%')

              Row({ space: 8 }) {
                Text(providerLoginCommand(this.mustProvider().name))
                  .fontFamily('monospace')
                  .fontSize(13)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                Row({ space: 4 }) {
                  HermeshSymbol({
                    name: 'doc.on.doc',
                    sizeVp: 13,
                    color: this.palette.brandAccent,
                  })
                  Text(L('Copy'))
                    .fontSize(12.5)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.palette.brandAccent)
                }
                .onClick(() => {
                  triggerLightHaptic();
                  copyTextToClipboard(providerLoginCommand(this.mustProvider().name));
                  AppStore.instance.showToast(L('Copied'));
                })
              }
              .width('100%')
              .padding(11)
              .backgroundColor(this.palette.surfaceCode)
              .borderRadius(12)
              .border({ width: 0.5, color: this.palette.borderSubtle })
            }
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.warningSoft)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.indicatorOrange })
        }

        // Default Model / Reasoning Effort / Codex Speed Inset-Grouped Card
        if (!this.mustProvider().disabled && this.mustProvider().available && this.mustProvider().models.length > 0) {
          Column({ space: 8 }) {
            Text(L('Default Model'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            Column() {
              Row({ space: 8 }) {
                Text(L('Model'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                Text(this.selectedModelLabel(this.mustProvider()))
                  .fontSize(14)
                  .fontColor(this.palette.inkSecondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                HermeshSymbol({
                  name: 'chevron.down',
                  sizeVp: 13,
                  color: this.palette.inkTertiary,
                })
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 12, bottom: 12 })
              .enabled(this.findMachine()?.online === true)
              .bindMenu(this.renderModelMenu())

              if (this.mustProvider().efforts.length > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Text(L('Reasoning Effort'))
                    .fontSize(15)
                    .fontColor(this.palette.ink)
                  Blank()
                  Text(this.selectedEffortLabel(this.mustProvider()))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  HermeshSymbol({
                    name: 'chevron.down',
                    sizeVp: 13,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                .enabled(this.findMachine()?.online === true)
                .bindMenu(this.renderEffortMenu())
              }

              if (this.mustProvider().name === 'codex') {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Text(L('Speed'))
                    .fontSize(15)
                    .fontColor(this.palette.ink)
                  Blank()
                  Text(this.selectedSpeedLabel(this.mustProvider()))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  HermeshSymbol({
                    name: 'chevron.down',
                    sizeVp: 13,
                    color: this.palette.inkTertiary,
                  })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                .enabled(this.findMachine()?.online === true)
                .bindMenu(this.renderSpeedMenu())
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              L(
                'Sessions an agent starts here without naming a model use these. %@’s own settings stay as they are.',
                this.mustProvider().title
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }

        // Per-Provider Proxy Override Inset-Grouped Section
        if (!this.mustProvider().disabled && this.mustProvider().available) {
          Column({ space: 8 }) {
            Text(L('Network'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            Column() {
              this.renderProxyModeChoiceRow(
                '',
                L('Follow Default (%@)', this.defaultRouteLabel(this.findMachine()))
              )

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              this.renderProxyModeChoiceRow('direct', L('Always Direct'))

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              this.renderProxyModeChoiceRow('custom', L('Custom Proxy'))

              if (this.proxyMode === 'custom') {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Text(L('Server'))
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                  TextInput({ text: this.proxyUrl, placeholder: 'socks5://127.0.0.1:7895' })
                    .layoutWeight(1)
                    .height(38)
                    .fontFamily('monospace')
                    .placeholderFont({ size: 13, family: 'sans-serif' })
                    .fontSize(13)
                    .textAlign(TextAlign.End)
                    .fontColor(this.proxyUrlInvalid ? this.palette.danger : this.palette.ink)
                    .backgroundColor(Color.Transparent)
                    .padding({ left: 6, right: 6 })
                    .onChange((v: string) => {
                      this.proxyUrl = v;
                      this.proxyUrlInvalid = false;
                    })
                    .onSubmit(() => {
                      this.saveCustomProviderProxy();
                    })

                  if (this.proxyProbing) {
                    LoadingProgress()
                      .width(18)
                      .height(18)
                      .color(this.palette.inkSecondary)
                  } else {
                    Button(
                      this.proxyProbeMs >= 0
                        ? `${this.proxyProbeMs} ms`
                        : this.proxyProbeErr.length > 0
                          ? this.proxyProbeErr
                          : L('Test')
                    )
                      .height(30)
                      .padding({ left: 12, right: 12 })
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .backgroundColor(
                        this.proxyProbeMs >= 0
                          ? this.palette.successSoft
                          : this.proxyProbeErr.length > 0
                            ? this.palette.dangerSoft
                            : this.palette.brandAccent
                      )
                      .fontColor(
                        this.proxyProbeMs >= 0
                          ? this.palette.success
                          : this.proxyProbeErr.length > 0
                            ? this.palette.danger
                            : '#FFFFFF'
                      )
                      .borderRadius(15)
                      .onClick(() => {
                        triggerLightHaptic();
                        this.probeCustomProviderProxy();
                      })
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 6, bottom: 6 })

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row() {
                  Text(L('Authentication'))
                    .fontSize(15)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)
                  Toggle({ type: ToggleType.Switch, isOn: this.proxyAuth })
                    .selectedColor(this.palette.brandAccent)
                    .onChange((isOn: boolean) => {
                      this.proxyAuth = isOn;
                    })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 8, bottom: 8 })

                if (this.proxyAuth) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 16 })

                  Row({ space: 8 }) {
                    Text(L('Username'))
                      .fontSize(14.5)
                      .fontColor(this.palette.ink)
                    TextInput({ text: this.proxyUser, placeholder: L('Username') })
                      .layoutWeight(1)
                      .height(38)
                      .fontFamily('monospace')
                      .placeholderFont({ size: 13, family: 'sans-serif' })
                      .fontSize(13)
                      .textAlign(TextAlign.End)
                      .fontColor(this.palette.ink)
                      .backgroundColor(Color.Transparent)
                      .onChange((v: string) => {
                        this.proxyUser = v;
                      })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 50 })
                  .padding({ left: 16, right: 16, top: 6, bottom: 6 })

                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 16 })

                  Row({ space: 8 }) {
                    Text(L('Password'))
                      .fontSize(14.5)
                      .fontColor(this.palette.ink)
                    TextInput({
                      text: this.proxyPass,
                      placeholder: this.proxyHasPass ? '••••••••' : L('Password'),
                    })
                      .type(InputType.Password)
                      .layoutWeight(1)
                      .height(38)
                      .placeholderFont({ size: 13, family: 'sans-serif' })
                      .fontSize(13)
                      .textAlign(TextAlign.End)
                      .fontColor(this.palette.ink)
                      .backgroundColor(Color.Transparent)
                      .onChange((v: string) => {
                        this.proxyPass = v;
                      })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 50 })
                  .padding({ left: 16, right: 16, top: 6, bottom: 6 })
                }

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                // Bypass Chips
                Column({ space: 8 }) {
                  Text(L('Bypass'))
                    .fontSize(13.5)
                    .fontColor(this.palette.ink)
                    .width('100%')

                  Flex({ wrap: FlexWrap.Wrap }) {
                    Text('localhost · 127.0.0.1')
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.inkSecondary)
                      .backgroundColor(this.palette.surfaceElevated)
                      .borderRadius(6)
                      .padding({ left: 8, right: 8, top: 4, bottom: 4 })
                      .margin({ right: 6, bottom: 6 })

                    ForEach(
                      this.proxyBypass,
                      (bp: string) => {
                        Row({ space: 4 }) {
                          Text(bp)
                            .fontFamily('monospace')
                            .fontSize(11.5)
                            .fontColor(this.palette.accentText)
                          HermeshSymbol({
                            name: 'xmark',
                            sizeVp: 10,
                            color: this.palette.accentText,
                          })
                        }
                        .backgroundColor(this.palette.brandAccentSoft)
                        .borderRadius(6)
                        .padding({ left: 8, right: 7, top: 4, bottom: 4 })
                        .margin({ right: 6, bottom: 6 })
                        .onClick(() => {
                          triggerLightHaptic();
                          this.removeBypassItem(bp);
                        })
                      },
                      (bp: string) => `ag-bp-${bp}`
                    )
                  }
                  .width('100%')

                  TextInput({
                    text: this.bypassInput,
                    placeholder: this.proxyBypass.length === 0 ? L('Add host or CIDR…') : L('Add…'),
                  })
                    .height(38)
                    .fontFamily('monospace')
                    .placeholderFont({ size: 12.5, family: 'sans-serif' })
                    .fontSize(12.5)
                    .fontColor(this.palette.ink)
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(10)
                    .onChange((v: string) => {
                      this.bypassInput = v;
                      if (v.includes(',') || v.includes('，') || v.includes(';') || v.includes(' ')) {
                        this.commitBypassInput();
                      }
                    })
                    .onSubmit(() => {
                      this.commitBypassInput();
                    })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Column() {
                  Button(L('Save Proxy Settings'))
                    .width('100%')
                    .height(42)
                    .fontSize(14)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(14)
                    .onClick(() => {
                      triggerLightHaptic();
                      this.saveCustomProviderProxy();
                    })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 12, bottom: 14 })
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })
          }
          .width('100%')
        }

        // CLI Maintenance & Availability Smoke Test
        if (!this.mustProvider().disabled && this.mustProvider().available) {
          Column({ space: 8 }) {
            Text(
              this.mustProvider().managedVersion.length > 0
                ? L('Installation and Updates')
                : L('Command-Line Tool')
            )
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            Column() {
              Row({ space: 8 }) {
                Column({ space: 3 }) {
                  Text(
                    this.mustProvider().managedVersion.length > 0
                      ? L('Installed Version')
                      : L('Installation Source')
                  )
                    .fontSize(15)
                    .fontColor(this.palette.ink)

                  if (this.mustProvider().managedVersion.length > 0) {
                    Row({ space: 4 }) {
                      Text(this.mustProvider().version)
                        .fontFamily('monospace')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkSecondary)
                        .fontFeature('"tnum" 1')
                      Text('·')
                        .fontSize(11.5)
                        .fontColor(this.palette.inkTertiary)
                      if (this.mustProvider().nativeInstaller) {
                        Text(L('Official Installer'))
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                      } else {
                        Text(`npm (${providerManagedPackageName(this.mustProvider().name)})`)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                    }

                    if (
                      isNewerReleaseVersion(
                        this.mustProvider().targetVersion,
                        this.mustProvider().managedVersion
                      )
                    ) {
                      Text(L('Update %@ available', this.mustProvider().targetVersion))
                        .fontSize(11.5)
                        .fontColor(this.palette.brandAccent)
                        .fontFeature('"tnum" 1')
                    }

                    if (
                      this.mustProvider().activeOperationPhase === 'failed' &&
                      this.mustProvider().activeOperationDetail.length > 0
                    ) {
                      Text(this.mustProvider().activeOperationDetail)
                        .fontSize(11.5)
                        .fontColor(this.palette.indicatorOrange)
                    }
                  }
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                if (
                  this.mustProvider().managedVersion.length > 0 &&
                  isProviderOpActive(this.mustProvider().activeOperationPhase)
                ) {
                  Row({ space: 6 }) {
                    if (this.findMachine()?.online === true) {
                      LoadingProgress()
                        .width(15)
                        .height(15)
                        .color(this.palette.inkSecondary)
                    }
                    Text(
                      this.findMachine()?.online === true
                        ? providerPhaseText(this.mustProvider().activeOperationPhase)
                        : L('Offline')
                    )
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)

                    if (
                      this.findMachine()?.online === true &&
                      (this.mustProvider().activeOperationPhase === 'preflight' ||
                        this.mustProvider().activeOperationPhase === 'waiting')
                    ) {
                      Button(L('Cancel'))
                        .height(28)
                        .padding({ left: 12, right: 12 })
                        .fontSize(12)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.surfaceElevated)
                        .fontColor(this.palette.ink)
                        .borderRadius(14)
                        .enabled(!this.maintaining)
                        .onClick(() => {
                          const p: MachineProviderDetailDto | null = this.findProvider(
                            this.getDetail()
                          );
                          if (p !== null) {
                            triggerLightHaptic();
                            this.submitProviderMaintenance(p, 'cancel');
                          }
                        })
                    }
                  }
                } else if (
                  this.mustProvider().managedVersion.length > 0 &&
                  this.mustProvider().activeOperationPhase === 'interrupted'
                ) {
                  Button(L('Check Again'))
                    .height(28)
                    .padding({ left: 12, right: 12 })
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.surfaceElevated)
                    .fontColor(this.palette.ink)
                    .borderRadius(14)
                    .enabled(this.findMachine()?.online === true && !this.maintaining)
                    .onClick(() => {
                      const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                      if (p !== null) {
                        triggerLightHaptic();
                        this.submitProviderMaintenance(p, 'verify');
                      }
                    })
                } else if (
                  this.mustProvider().managedVersion.length > 0 &&
                  isNewerReleaseVersion(
                    this.mustProvider().targetVersion,
                    this.mustProvider().managedVersion
                  )
                ) {
                  Button(
                    this.hasActiveAgentSession(this.mustProvider().name)
                      ? L('Update When Idle')
                      : L('Update')
                  )
                    .height(30)
                    .padding({ left: 13, right: 13 })
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(15)
                    .enabled(this.findMachine()?.online === true && !this.maintaining)
                    .onClick(() => {
                      const p: MachineProviderDetailDto | null = this.findProvider(this.getDetail());
                      if (p !== null) {
                        triggerLightHaptic();
                        this.submitProviderMaintenance(p, 'update');
                      }
                    })
                } else {
                  Text(
                    this.mustProvider().managedVersion.length > 0
                      ? this.mustProvider().targetVersion.length > 0
                        ? L('Up to date')
                        : ''
                      : L('External')
                  )
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                }
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 12, bottom: 12 })

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              Column({ space: 10 }) {
                Button(L('Test'))
                  .width('100%')
                  .height(42)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(14)
                  .enabled(
                    !this.testing &&
                      this.findMachine()?.online === true &&
                      this.mustProvider().loggedIn &&
                      !isProviderOpActive(this.mustProvider().activeOperationPhase)
                  )
                  .opacity(
                    !this.testing &&
                      this.findMachine()?.online === true &&
                      this.mustProvider().loggedIn &&
                      !isProviderOpActive(this.mustProvider().activeOperationPhase)
                      ? 1
                      : 0.45
                  )
                  .onClick(() => {
                    triggerLightHaptic();
                    this.runSmokeTest();
                  })

                if (this.testing) {
                  Row({ space: 8 }) {
                    LoadingProgress()
                      .width(16)
                      .height(16)
                      .color(this.palette.inkSecondary)
                    Text(L('Test'))
                      .fontSize(12.5)
                      .fontColor(this.palette.inkSecondary)
                  }
                } else if (this.smokeResultText().length > 0) {
                  Row({ space: 6 }) {
                    HermeshSymbol({
                      name:
                        this.smokeResult !== null && this.smokeResult.ok
                          ? 'checkmark.circle.fill'
                          : 'xmark.circle.fill',
                      sizeVp: 15,
                      color:
                        this.smokeResult !== null && this.smokeResult.ok
                          ? this.palette.success
                          : this.palette.danger,
                    })
                    Text(this.smokeResultText())
                      .fontSize(12.5)
                      .fontColor(
                        this.smokeResult !== null && this.smokeResult.ok
                          ? this.palette.success
                          : this.palette.danger
                      )
                      .fontFeature('"tnum" 1')
                      .layoutWeight(1)
                  }
                  .width('100%')
                }
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 12, bottom: 14 })
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              this.mustProvider().managedVersion.length > 0
                ? L(
                    'One short turn, in a folder of its own, confirms %@ works on %@. It keeps no session.',
                    this.mustProvider().title,
                    this.findMachine()?.name ?? ''
                  )
                : L(
                    'Updates are managed by the original installer. Testing runs one short turn on %@ without keeping a session.',
                    this.findMachine()?.name ?? ''
                  )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 32 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderProxyModeChoiceRow(modeKey: string, label: string) {
    Row({ space: 8 }) {
      Text(label)
        .fontSize(15)
        .fontColor(this.palette.ink)
        .layoutWeight(1)
      if (this.proxyMode === modeKey) {
        HermeshSymbol({
          name: 'checkmark',
          sizeVp: 15,
          color: this.palette.brandAccent,
        })
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 50 })
    .padding({ left: 16, right: 16, top: 12, bottom: 12 })
    .onClick(() => {
      if (this.findMachine()?.online === true && this.proxyMode !== modeKey) {
        triggerLightHaptic();
        this.applyProviderProxyMode(modeKey);
      }
    })
  }
}

// --- 8. Provider Installation & Update Activity (`ProviderHistory`) ---

@Component
struct ProviderHistoryRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  private operationRows(): Array<MachineProviderDetailDto> {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return [];
    const detail: MachineDetailDto | null = eng.getMachineDetail(this.machineId);
    if (detail === null) return [];
    const out: Array<MachineProviderDetailDto> = [];
    for (let i = 0; i < detail.providers.length; i++) {
      const p: MachineProviderDetailDto = detail.providers[i];
      if (p.activeOperationAction.length > 0 || p.activeOperationPhase.length > 0) {
        out.push(p);
      }
    }
    return out;
  }

  build() {
    Column() {
      EnvRouteHeaderBar({
        title: L('Installation and Update Activity'),
        forceBack: true,
        palette: this.palette,
      })

      Scroll() {
        Column({ space: 12 }) {
          if (this.operationRows().length === 0) {
            Column({ space: 10 }) {
              HermeshSymbol({
                name: 'clock.arrow.circlepath',
                sizeVp: 32,
                color: this.palette.inkTertiary,
              })
              Text(L('No provider tasks yet.'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
            }
            .width('100%')
            .padding({ top: 52, bottom: 52 })
            .alignItems(HorizontalAlign.Center)
          } else {
            Column() {
              ForEach(
                this.operationRows(),
                (p: MachineProviderDetailDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 60 })
                    }
                    Row({ space: 12 }) {
                      AgentLogoView({
                        agentId: p.name,
                        sizeVp: 32,
                        isDark: this.palette.isDark,
                      })

                      Column({ space: 3 }) {
                        Text(p.title)
                          .fontSize(15)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)

                        Text(
                          `${
                            p.activeOperationAction.length > 0
                              ? providerActionText(p.activeOperationAction)
                              : L('Installed Version')
                          }${
                            p.targetVersion.length > 0
                              ? ` ${p.targetVersion}`
                              : p.managedVersion.length > 0
                                ? ` ${p.managedVersion}`
                                : ''
                          } · ${
                            p.activeOperationPhase.length > 0
                              ? providerPhaseText(p.activeOperationPhase)
                              : L('Completed')
                          }`
                        )
                          .fontSize(12.5)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')

                        if (p.activeOperationDetail.length > 0) {
                          Text(p.activeOperationDetail)
                            .fontSize(12)
                            .fontColor(
                              p.activeOperationPhase === 'failed'
                                ? this.palette.danger
                                : this.palette.inkTertiary
                            )
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 54 })
                    .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                  }
                },
                (p: MachineProviderDetailDto) =>
                  `op-${p.name}-${p.activeOperationAction}-${p.activeOperationPhase}-${p.managedVersion}-${this.palette.isDark}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })
          }
        }
        .width('100%')
        .padding(16)
      }
      .align(Alignment.Top)
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
  }
}

// --- 9. Environment Network Proxy & Provider Exceptions (`Network`) ---

@Component
struct NetworkRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State mode: string = 'system';
  @State urlText: string = 'http://127.0.0.1:7890';
  @State authOn: boolean = false;
  @State username: string = '';
  @State password: string = '';
  @State hasPassword: boolean = false;
  @State bypassList: Array<string> = [];
  @State bypassDraft: string = '';
  @State urlError: boolean = false;
  @State probing: boolean = false;
  @State probeMs: number = -1;
  @State probeErr: string = '';

  @State showAddExceptionPicker: boolean = false;
  @State editingExceptionAgent: string = '';
  @State exUrl: string = 'socks5://127.0.0.1:7895';
  @State exAuth: boolean = false;
  @State exUser: string = '';
  @State exPass: string = '';
  @State exHasPass: boolean = false;
  @State exBypass: Array<string> = [];
  @State exBypassDraft: string = '';
  @State exUrlErr: boolean = false;
  @State exProbing: boolean = false;
  @State exProbeMs: number = -1;
  @State exProbeErr: string = '';

  aboutToAppear(): void {
    const detail: MachineDetailDto | null = this.getDetail();
    if (detail !== null) {
      const dp: NetworkProxyViewDto = detail.defaultProxy;
      this.mode = dp.mode.length > 0 ? dp.mode : 'system';
      this.urlText =
        dp.url.length > 0
          ? dp.url
          : dp.detectedSystemUrl.length > 0
            ? dp.detectedSystemUrl
            : 'http://127.0.0.1:7890';
      this.username = dp.username;
      this.hasPassword = dp.hasPassword;
      this.authOn = dp.username.length > 0 || dp.hasPassword;
      const bp: Array<string> = [];
      for (let i = 0; i < dp.bypassList.length; i++) bp.push(dp.bypassList[i]);
      this.bypassList = bp;
    }
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private getDetail(): MachineDetailDto | null {
    const eng = AppStore.instance.getEngine();
    return eng !== null ? eng.getMachineDetail(this.machineId) : null;
  }

  private selectMode(nextMode: string): void {
    if (this.mode === nextMode) return;
    this.mode = nextMode;
    this.urlError = false;
    this.probeMs = -1;
    this.probeErr = '';
    if (nextMode === 'custom') {
      this.saveDefaultProxy();
      return;
    }
    const eng = AppStore.instance.getEngine();
    if (eng !== null) {
      eng
        .setMachineOrProviderProxy(this.machineId, '', nextMode, '', '', '', false, [])
        .catch((e: Error) => {
          AppStore.instance.showProblem(e.message);
        });
    }
  }

  private flushBypass(): void {
    if (this.bypassDraft.trim().length === 0) {
      this.bypassDraft = '';
      return;
    }
    this.bypassList = parseProxyBypassEntries(this.bypassDraft, this.bypassList);
    this.bypassDraft = '';
  }

  private removeBypassChip(entry: string): void {
    const next: Array<string> = [];
    for (let i = 0; i < this.bypassList.length; i++) {
      if (this.bypassList[i] !== entry) next.push(this.bypassList[i]);
    }
    this.bypassList = next;
  }

  private flushExBypass(): void {
    if (this.exBypassDraft.trim().length === 0) {
      this.exBypassDraft = '';
      return;
    }
    this.exBypass = parseProxyBypassEntries(this.exBypassDraft, this.exBypass);
    this.exBypassDraft = '';
  }

  private removeExBypassChip(entry: string): void {
    const next: Array<string> = [];
    for (let i = 0; i < this.exBypass.length; i++) {
      if (this.exBypass[i] !== entry) next.push(this.exBypass[i]);
    }
    this.exBypass = next;
  }

  private defaultConnectionFooterText(detail: MachineDetailDto | null): string {
    const exCount: number = this.exceptionProviders(detail).length;
    if (this.mode === 'system') {
      return exCount === 0
        ? L('No extra intervention; everything follows this environment’s system and shell settings.')
        : L('Except for the %lld provider exceptions below, everything else follows system settings.', exCount);
    }
    if (this.mode === 'custom') {
      return exCount === 0
        ? L('All providers, CLI installs, and Git on this environment use this proxy.')
        : L(
            'Except for the %lld provider exceptions below, all other providers, CLI installs, and Git use this proxy.',
            exCount
          );
    }
    return exCount === 0
      ? L('Ignores system proxy; all providers and Git on this environment connect directly.')
      : L('Except for the %lld provider exceptions below, everything else connects directly.', exCount);
  }

  private saveDefaultProxy(): void {
    this.flushBypass();
    if (this.mode !== 'custom') {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        eng
          .setMachineOrProviderProxy(this.machineId, '', this.mode, '', '', '', false, [])
          .catch((e: Error) => {
            AppStore.instance.showProblem(e.message);
          });
      }
      return;
    }
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.urlText);
    if (!norm.ok) {
      this.urlError = true;
      return;
    }
    this.urlError = false;
    this.urlText = norm.url;
    if (norm.hasEmbeddedAuth) {
      this.authOn = true;
      if (norm.username.length > 0) this.username = norm.username;
      if (norm.password.length > 0) this.password = norm.password;
    }
    const user: string = this.authOn ? this.username.trim() : '';
    const pass: string = this.authOn ? this.password : '';
    const keepPass: boolean = this.authOn && pass.length === 0 && this.hasPassword && user.length > 0;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    eng
      .setMachineOrProviderProxy(
        this.machineId,
        '',
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.bypassList
      )
      .then(() => {
        if (pass.length > 0) {
          this.hasPassword = true;
          this.password = '';
        }
      })
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private probeDefaultProxy(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.probing) return;
    if (this.mode === 'system') {
      this.probing = true;
      this.probeMs = -1;
      this.probeErr = '';
      eng
        .testMachineOrProviderProxy(this.machineId, '', 'system', '', '', '', false, [])
        .then((res: ProxyTestResultDto) => {
          if (res.ok) this.probeMs = res.millis;
          else this.probeErr = L('Unreachable');
        })
        .catch(() => {
          this.probeErr = L('Unreachable');
        })
        .finally(() => {
          this.probing = false;
        });
      return;
    }
    this.flushBypass();
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.urlText);
    if (!norm.ok) {
      this.urlError = true;
      this.probeErr = L('Invalid');
      return;
    }
    this.urlError = false;
    const user: string = this.authOn ? this.username.trim() : '';
    const pass: string = this.authOn ? this.password : '';
    const keepPass: boolean = this.authOn && pass.length === 0 && this.hasPassword && user.length > 0;
    this.probing = true;
    this.probeMs = -1;
    this.probeErr = '';
    eng
      .testMachineOrProviderProxy(
        this.machineId,
        '',
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.bypassList
      )
      .then((res: ProxyTestResultDto) => {
        if (res.ok) this.probeMs = res.millis;
        else this.probeErr = L('Unreachable');
      })
      .catch(() => {
        this.probeErr = L('Unreachable');
      })
      .finally(() => {
        this.probing = false;
      });
  }

  private exceptionProviders(detail: MachineDetailDto | null): Array<MachineProviderDetailDto> {
    const out: Array<MachineProviderDetailDto> = [];
    if (detail === null) return out;
    for (let i = 0; i < detail.providers.length; i++) {
      const p: MachineProviderDetailDto = detail.providers[i];
      if (p.proxyOverride !== null && p.proxyOverride.mode.length > 0) {
        out.push(p);
      }
    }
    return out;
  }

  private availableExceptionChoices(detail: MachineDetailDto | null): Array<string> {
    const taken: Array<string> = [];
    const exs: Array<MachineProviderDetailDto> = this.exceptionProviders(detail);
    for (let i = 0; i < exs.length; i++) taken.push(exs[i].name);
    const out: Array<string> = [];
    if (detail !== null) {
      for (let i = 0; i < detail.providers.length; i++) {
        const name: string = detail.providers[i].name;
        if (!taken.includes(name)) {
          out.push(name);
          taken.push(name);
        }
      }
    }
    for (let i = 0; i < ALL_CODING_AGENT_IDS.length; i++) {
      const id: string = ALL_CODING_AGENT_IDS[i];
      if (!taken.includes(id)) out.push(id);
    }
    return out;
  }

  private beginEditException(agent: string): void {
    const detail: MachineDetailDto | null = this.getDetail();
    let ov: NetworkProxyViewDto | null = null;
    if (detail !== null) {
      for (let i = 0; i < detail.providers.length; i++) {
        if (detail.providers[i].name === agent) {
          ov = detail.providers[i].proxyOverride;
          break;
        }
      }
    }
    if (ov !== null && ov.mode === 'custom') {
      this.exUrl = ov.url;
      this.exUser = ov.username;
      this.exPass = '';
      this.exHasPass = ov.hasPassword;
      this.exAuth = ov.username.length > 0 || ov.hasPassword;
      const bp: Array<string> = [];
      for (let i = 0; i < ov.bypassList.length; i++) bp.push(ov.bypassList[i]);
      this.exBypass = bp;
    } else {
      this.exUrl = this.urlText.length > 0 ? this.urlText : 'socks5://127.0.0.1:7895';
      this.exUser = '';
      this.exPass = '';
      this.exHasPass = false;
      this.exAuth = false;
      this.exBypass = [];
    }
    this.exBypassDraft = '';
    this.exUrlErr = false;
    this.exProbing = false;
    this.exProbeMs = -1;
    this.exProbeErr = '';
    this.editingExceptionAgent = agent;
  }

  private probeExceptionCustom(): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null || this.exProbing || this.editingExceptionAgent.length === 0) return;
    this.flushExBypass();
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.exUrl);
    if (!norm.ok) {
      this.exUrlErr = true;
      this.exProbeErr = L('Invalid');
      return;
    }
    this.exUrlErr = false;
    this.exUrl = norm.url;
    if (norm.hasEmbeddedAuth) {
      this.exAuth = true;
      if (norm.username.length > 0) this.exUser = norm.username;
      if (norm.password.length > 0) this.exPass = norm.password;
    }
    const user: string = this.exAuth ? this.exUser.trim() : '';
    const pass: string = this.exAuth ? this.exPass : '';
    const keepPass: boolean = this.exAuth && pass.length === 0 && this.exHasPass && user.length > 0;
    this.exProbing = true;
    this.exProbeMs = -1;
    this.exProbeErr = '';
    eng
      .testMachineOrProviderProxy(
        this.machineId,
        this.editingExceptionAgent,
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.exBypass
      )
      .then((res: ProxyTestResultDto) => {
        if (res.ok) {
          this.exProbeMs = res.millis;
        } else {
          this.exProbeErr = L('Unreachable');
        }
      })
      .catch(() => {
        this.exProbeErr = L('Unreachable');
      })
      .finally(() => {
        this.exProbing = false;
      });
  }

  private setExceptionDirectOrClear(agent: string, mode: string): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    eng
      .setMachineOrProviderProxy(this.machineId, agent, mode, '', '', '', false, [])
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private saveExceptionCustom(): void {
    this.flushExBypass();
    const norm: NormalizedProxyUrlDto = normalizeNetworkProxyUrl(this.exUrl);
    if (!norm.ok) {
      this.exUrlErr = true;
      return;
    }
    this.exUrlErr = false;
    this.exUrl = norm.url;
    if (norm.hasEmbeddedAuth) {
      this.exAuth = true;
      if (norm.username.length > 0) this.exUser = norm.username;
      if (norm.password.length > 0) this.exPass = norm.password;
    }
    const user: string = this.exAuth ? this.exUser.trim() : '';
    const pass: string = this.exAuth ? this.exPass : '';
    const keepPass: boolean = this.exAuth && pass.length === 0 && this.exHasPass && user.length > 0;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const targetAgent: string = this.editingExceptionAgent;
    this.editingExceptionAgent = '';
    eng
      .setMachineOrProviderProxy(
        this.machineId,
        targetAgent,
        'custom',
        norm.url,
        user,
        pass,
        keepPass,
        this.exBypass
      )
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: L('Network'),
          forceBack: true,
          palette: this.palette,
        })

        this.renderNetworkScroll()
      }
      .width('100%')
      .height('100%')

      if (this.showAddExceptionPicker) {
        this.renderAddExceptionModal()
      }

      if (this.editingExceptionAgent.length > 0) {
        this.renderEditExceptionModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderExceptionRowMenu(providerName: string) {
    Menu() {
      MenuItem({ content: L('Custom Proxy…') })
        .onClick(() => {
          if (this.findMachine()?.online === true) {
            triggerLightHaptic();
            this.beginEditException(providerName);
          }
        })
      MenuItem({ content: L('Always Direct') })
        .onClick(() => {
          if (this.findMachine()?.online === true) {
            triggerLightHaptic();
            this.setExceptionDirectOrClear(providerName, 'direct');
          }
        })
      MenuItem({ content: L('Follow Default') })
        .onClick(() => {
          if (this.findMachine()?.online === true) {
            triggerLightHaptic();
            this.setExceptionDirectOrClear(providerName, '');
          }
        })
    }
  }

  @Builder
  renderNetworkScroll() {
    Scroll() {
      Column({ space: 18 }) {
        // Default Connection Section
        Column({ space: 8 }) {
          Text(L('Default Connection'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')

          Column() {
            // Segmented Control: System | Proxy | Direct
            Column() {
              Row({ space: 4 }) {
                this.renderModeTab('system', L('System'))
                this.renderModeTab('custom', L('Proxy'))
                this.renderModeTab('direct', L('Direct'))
              }
              .width('100%')
              .padding(3)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(10)
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })

            if (this.mode === 'system') {
              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              Row({ space: 8 }) {
                Text(L('Detected'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                Blank()
                if (
                  this.getDetail() !== null &&
                  this.getDetail()!.defaultProxy.detectedSystemUrl.length > 0
                ) {
                  Text(this.getDetail()!.defaultProxy.detectedSystemUrl)
                    .fontFamily('monospace')
                    .fontSize(12.5)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                } else {
                  Text(L('No proxy (Direct)'))
                    .fontSize(13.5)
                    .fontColor(this.palette.inkSecondary)
                    .maxLines(1)
                }
                this.renderProbeBadge()
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 10, bottom: 10 })
            }

            if (this.mode === 'custom') {
              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              Row({ space: 8 }) {
                Text(L('Server'))
                  .fontSize(14.5)
                  .fontColor(this.palette.ink)
                TextInput({ text: this.urlText, placeholder: 'http://127.0.0.1:7890' })
                  .layoutWeight(1)
                  .height(38)
                  .fontFamily('monospace')
                  .placeholderFont({ size: 13, family: 'sans-serif' })
                  .fontSize(13)
                  .textAlign(TextAlign.End)
                  .fontColor(this.urlError ? this.palette.danger : this.palette.ink)
                  .backgroundColor(Color.Transparent)
                  .padding({ left: 6, right: 6 })
                  .onChange((v: string) => {
                    this.urlText = v;
                    this.urlError = false;
                  })
                  .onSubmit(() => {
                    this.saveDefaultProxy();
                  })
                this.renderProbeBadge()
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 6, bottom: 6 })

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              Row() {
                Text(L('Authentication'))
                  .fontSize(15)
                  .fontColor(this.palette.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.authOn })
                  .selectedColor(this.palette.brandAccent)
                  .onChange((isOn: boolean) => {
                    this.authOn = isOn;
                  })
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 8, bottom: 8 })

              if (this.authOn) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Text(L('Username'))
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                  TextInput({ text: this.username, placeholder: L('Username') })
                    .layoutWeight(1)
                    .height(38)
                    .fontFamily('monospace')
                    .placeholderFont({ size: 13, family: 'sans-serif' })
                    .fontSize(13)
                    .textAlign(TextAlign.End)
                    .fontColor(this.palette.ink)
                    .backgroundColor(Color.Transparent)
                    .onChange((v: string) => {
                      this.username = v;
                    })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 6, bottom: 6 })

                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Text(L('Password'))
                    .fontSize(14.5)
                    .fontColor(this.palette.ink)
                  TextInput({
                    text: this.password,
                    placeholder: this.hasPassword ? '••••••••' : L('Password'),
                  })
                    .type(InputType.Password)
                    .layoutWeight(1)
                    .height(38)
                    .placeholderFont({ size: 13, family: 'sans-serif' })
                    .fontSize(13)
                    .textAlign(TextAlign.End)
                    .fontColor(this.palette.ink)
                    .backgroundColor(Color.Transparent)
                    .onChange((v: string) => {
                      this.password = v;
                    })
                }
                .width('100%')
                .constraintSize({ minHeight: 50 })
                .padding({ left: 16, right: 16, top: 6, bottom: 6 })
              }

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              // Bypass Chip Editor
              Column({ space: 8 }) {
                Text(L('Bypass'))
                  .fontSize(13.5)
                  .fontColor(this.palette.ink)
                  .width('100%')

                Flex({ wrap: FlexWrap.Wrap }) {
                  Text('localhost · 127.0.0.1')
                    .fontFamily('monospace')
                    .fontSize(11.5)
                    .fontColor(this.palette.inkSecondary)
                    .backgroundColor(this.palette.surfaceElevated)
                    .borderRadius(6)
                    .padding({ left: 8, right: 8, top: 4, bottom: 4 })
                    .margin({ right: 6, bottom: 6 })

                  ForEach(
                    this.bypassList,
                    (item: string) => {
                      Row({ space: 4 }) {
                        Text(item)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.accentText)
                        HermeshSymbol({
                          name: 'xmark',
                          sizeVp: 10,
                          color: this.palette.accentText,
                        })
                      }
                      .backgroundColor(this.palette.brandAccentSoft)
                      .borderRadius(6)
                      .padding({ left: 8, right: 7, top: 4, bottom: 4 })
                      .margin({ right: 6, bottom: 6 })
                      .onClick(() => {
                        triggerLightHaptic();
                        this.removeBypassChip(item);
                      })
                    },
                    (item: string) => `net-bp-${item}`
                  )
                }
                .width('100%')

                TextInput({
                  text: this.bypassDraft,
                  placeholder: this.bypassList.length === 0 ? L('Add host or CIDR…') : L('Add…'),
                })
                  .height(38)
                  .fontFamily('monospace')
                  .placeholderFont({ size: 12.5, family: 'sans-serif' })
                  .fontSize(12.5)
                  .fontColor(this.palette.ink)
                  .backgroundColor(this.palette.surfaceElevated)
                  .borderRadius(10)
                  .onChange((v: string) => {
                    this.bypassDraft = v;
                    if (v.includes(',') || v.includes('，') || v.includes(';') || v.includes(' ')) {
                      this.flushBypass();
                    }
                  })
                  .onSubmit(() => {
                    this.flushBypass();
                  })
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 12, bottom: 12 })

              Row()
                .width('100%')
                .height(0.5)
                .backgroundColor(this.palette.separator)
                .margin({ left: 16 })

              Column() {
                Button(L('Save Proxy Settings'))
                  .width('100%')
                  .height(42)
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .backgroundColor(this.palette.brandAccent)
                  .fontColor('#FFFFFF')
                  .borderRadius(14)
                  .enabled(this.findMachine()?.online === true)
                  .onClick(() => {
                    triggerLightHaptic();
                    this.saveDefaultProxy();
                  })
              }
              .width('100%')
              .padding({ left: 16, right: 16, top: 12, bottom: 14 })
            }
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(this.defaultConnectionFooterText(this.getDetail()))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .fontFeature('"tnum" 1')
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        // Per-Provider Proxy Exceptions Section
        Column({ space: 8 }) {
          Row({ space: 8 }) {
            Text(L('Provider Exceptions · Always overrides default'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)

            if (this.availableExceptionChoices(this.getDetail()).length > 0) {
              Row({ space: 4 }) {
                HermeshSymbol({
                  name: 'plus',
                  sizeVp: 11,
                  color: '#FFFFFF',
                })
                Text(L('Add'))
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor('#FFFFFF')
              }
              .padding({ left: 10, right: 11, top: 5, bottom: 5 })
              .backgroundColor(this.palette.brandAccent)
              .borderRadius(13)
              .opacity(this.findMachine()?.online === true ? 1 : 0.45)
              .onClick(() => {
                if (this.findMachine()?.online === true) {
                  triggerLightHaptic();
                  this.showAddExceptionPicker = true;
                }
              })
            }
          }
          .width('100%')
          .padding({ left: 4, right: 4 })

          Column() {
            if (this.exceptionProviders(this.getDetail()).length === 0) {
              Text(L('None — all providers use Default Connection'))
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
                .padding(16)
                .width('100%')
            } else {
              ForEach(
                this.exceptionProviders(this.getDetail()),
                (p: MachineProviderDetailDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 58 })
                    }
                    Row({ space: 12 }) {
                      AgentLogoView({
                        agentId: p.name,
                        sizeVp: 30,
                        isDark: this.palette.isDark,
                      })

                      Column({ space: 2 }) {
                        Text(p.title)
                          .fontSize(15)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)

                        if (p.proxyOverride !== null && p.proxyOverride.mode === 'custom') {
                          Row({ space: 4 }) {
                            if (
                              p.proxyOverride.username.length > 0 ||
                              p.proxyOverride.hasPassword
                            ) {
                              HermeshSymbol({
                                name: 'lock.fill',
                                sizeVp: 10,
                                color: this.palette.inkSecondary,
                              })
                            }
                            Text(p.proxyOverride.url)
                              .fontFamily('monospace')
                              .fontSize(11.5)
                              .fontColor(this.palette.inkSecondary)
                              .maxLines(1)
                              .textOverflow({ overflow: TextOverflow.Ellipsis })
                            if (p.proxyOverride.bypassList.length > 0) {
                              Text(L('· %lld bypass', p.proxyOverride.bypassList.length))
                                .fontSize(11)
                                .fontColor(this.palette.inkTertiary)
                                .fontFeature('"tnum" 1')
                            }
                          }
                          .width('100%')
                          .clip(true)
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)
                      .onClick(() => {
                        if (
                          this.findMachine()?.online === true &&
                          p.proxyOverride?.mode === 'custom'
                        ) {
                          triggerLightHaptic();
                          this.beginEditException(p.name);
                        }
                      })

                      Row({ space: 4 }) {
                        Text(
                          p.proxyOverride?.mode === 'custom' ? L('Proxy') : L('Always Direct')
                        )
                          .fontSize(13)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        HermeshSymbol({
                          name: 'chevron.down',
                          sizeVp: 12,
                          color: this.palette.inkSecondary,
                        })
                      }
                      .padding({ left: 10, right: 9, top: 6, bottom: 6 })
                      .backgroundColor(this.palette.surfaceElevated)
                      .borderRadius(8)
                      .enabled(this.findMachine()?.online === true)
                      .opacity(this.findMachine()?.online === true ? 1 : 0.5)
                      .bindMenu(this.renderExceptionRowMenu(p.name))
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 52 })
                    .padding({ left: 16, right: 16, top: 10, bottom: 10 })
                    .bindContextMenu(this.renderExceptionRowMenu(p.name), ResponseType.LongPress)
                  }
                },
                (p: MachineProviderDetailDto) =>
                  `ex-${p.name}-${p.proxyOverride?.mode ?? ''}-${p.proxyOverride?.url ?? ''}-${p.proxyOverride?.bypassList.join(',') ?? ''}-${this.palette.isDark}`
              )
            }
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 32 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderModeTab(modeKey: string, label: string) {
    Text(label)
      .fontSize(13)
      .fontWeight(this.mode === modeKey ? FontWeight.Bold : FontWeight.Medium)
      .fontColor(this.mode === modeKey ? this.palette.ink : this.palette.inkSecondary)
      .backgroundColor(this.mode === modeKey ? this.palette.surface : Color.Transparent)
      .borderRadius(8)
      .border({
        width: this.mode === modeKey ? 0.5 : 0,
        color: this.palette.borderSubtle,
      })
      .padding({ top: 7, bottom: 7 })
      .textAlign(TextAlign.Center)
      .layoutWeight(1)
      .onClick(() => {
        if (this.findMachine()?.online === true) {
          triggerLightHaptic();
          this.selectMode(modeKey);
        }
      })
  }

  @Builder
  renderProbeBadge() {
    if (this.probing) {
      LoadingProgress()
        .width(18)
        .height(18)
        .color(this.palette.inkSecondary)
    } else {
      Button(
        this.probeMs >= 0
          ? `${this.probeMs} ms`
          : this.probeErr.length > 0
            ? this.probeErr
            : L('Test')
      )
        .height(30)
        .padding({ left: 12, right: 12 })
        .fontSize(12)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(
          this.probeMs >= 0
            ? this.palette.successSoft
            : this.probeErr.length > 0
              ? this.palette.dangerSoft
              : this.palette.brandAccent
        )
        .fontColor(
          this.probeMs >= 0
            ? this.palette.success
            : this.probeErr.length > 0
              ? this.palette.danger
              : '#FFFFFF'
        )
        .borderRadius(15)
        .enabled(this.findMachine()?.online === true)
        .onClick(() => {
          triggerLightHaptic();
          this.probeDefaultProxy();
        })
    }
  }

  @Builder
  renderAddExceptionModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showAddExceptionPicker = false;
        })

      Column({ space: 12 }) {
        Row() {
          Text(L('Add'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.showAddExceptionPicker = false;
          })
        }
        .width('100%')

        Scroll() {
          Column() {
            ForEach(
              this.availableExceptionChoices(this.getDetail()),
              (agId: string, idx: number) => {
                Column() {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 50 })
                  }
                  Row({ space: 10 }) {
                    AgentLogoView({
                      agentId: agId,
                      sizeVp: 26,
                      isDark: this.palette.isDark,
                    })
                    Text(codingAgentTitle(agId))
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                      .layoutWeight(1)
                    Text(
                      DOMESTIC_DIRECT_AGENTS.includes(agId)
                        ? L('Always Direct')
                        : L('Custom Proxy…')
                    )
                      .fontSize(12.5)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 48 })
                  .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                  .onClick(() => {
                    triggerLightHaptic();
                    this.showAddExceptionPicker = false;
                    if (DOMESTIC_DIRECT_AGENTS.includes(agId)) {
                      this.setExceptionDirectOrClear(agId, 'direct');
                    } else {
                      this.beginEditException(agId);
                    }
                  })
                }
              },
              (agId: string) => `add-ex-${agId}-${this.palette.isDark}`
            )
          }
          .width('100%')
          .backgroundColor(this.palette.surfaceElevated)
          .borderRadius(14)
          .clip(true)
        }
        .align(Alignment.Top)
        .constraintSize({ maxHeight: 340 })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderEditExceptionModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.editingExceptionAgent = '';
        })

      Column({ space: 12 }) {
        Row({ space: 8 }) {
          AgentLogoView({
            agentId: this.editingExceptionAgent,
            sizeVp: 26,
            isDark: this.palette.isDark,
          })
          Text(`${codingAgentTitle(this.editingExceptionAgent)} · ${L('Custom Proxy')}`)
            .fontSize(16.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.editingExceptionAgent = '';
          })
        }
        .width('100%')

        Row({ space: 8 }) {
          TextInput({ text: this.exUrl, placeholder: 'socks5://127.0.0.1:7895' })
            .layoutWeight(1)
            .height(42)
            .fontFamily('monospace')
            .placeholderFont({ size: 13, family: 'sans-serif' })
            .fontSize(13)
            .fontColor(this.exUrlErr ? this.palette.danger : this.palette.ink)
            .backgroundColor(this.palette.bg)
            .borderRadius(12)
            .onChange((v: string) => {
              this.exUrl = v;
              this.exUrlErr = false;
              this.exProbeMs = -1;
              this.exProbeErr = '';
            })

          if (this.exProbing) {
            LoadingProgress()
              .width(20)
              .height(20)
              .color(this.palette.inkSecondary)
          } else {
            Button(
              this.exProbeMs >= 0
                ? `${this.exProbeMs} ms`
                : this.exProbeErr.length > 0
                  ? this.exProbeErr
                  : L('Test')
            )
              .height(34)
              .padding({ left: 13, right: 13 })
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(
                this.exProbeMs >= 0
                  ? this.palette.successSoft
                  : this.exProbeErr.length > 0
                    ? this.palette.dangerSoft
                    : this.palette.brandAccent
              )
              .fontColor(
                this.exProbeMs >= 0
                  ? this.palette.success
                  : this.exProbeErr.length > 0
                    ? this.palette.danger
                    : '#FFFFFF'
              )
              .borderRadius(17)
              .onClick(() => {
                triggerLightHaptic();
                this.probeExceptionCustom();
              })
          }
        }
        .width('100%')

        Row() {
          Text(L('Authentication'))
            .fontSize(14)
            .fontColor(this.palette.ink)
            .layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: this.exAuth })
            .selectedColor(this.palette.brandAccent)
            .onChange((isOn: boolean) => {
              this.exAuth = isOn;
            })
        }
        .width('100%')

        if (this.exAuth) {
          TextInput({ text: this.exUser, placeholder: L('Username') })
            .height(40)
            .fontFamily('monospace')
            .placeholderFont({ size: 12.5, family: 'sans-serif' })
            .fontSize(12.5)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.bg)
            .borderRadius(10)
            .onChange((v: string) => {
              this.exUser = v;
            })
          TextInput({
            text: this.exPass,
            placeholder: this.exHasPass ? '••••••••' : L('Password'),
          })
            .type(InputType.Password)
            .height(40)
            .placeholderFont({ size: 12.5, family: 'sans-serif' })
            .fontSize(12.5)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.bg)
            .borderRadius(10)
            .onChange((v: string) => {
              this.exPass = v;
            })
        }

        // Bypass Chips Editor for Exception Proxy
        Column({ space: 6 }) {
          Text(L('Bypass'))
            .fontSize(12.5)
            .fontColor(this.palette.inkSecondary)
            .width('100%')

          Flex({ wrap: FlexWrap.Wrap }) {
            Text('localhost · 127.0.0.1')
              .fontFamily('monospace')
              .fontSize(11)
              .fontColor(this.palette.inkSecondary)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(6)
              .padding({ left: 8, right: 8, top: 4, bottom: 4 })
              .margin({ right: 6, bottom: 6 })

            ForEach(
              this.exBypass,
              (bp: string) => {
                Row({ space: 4 }) {
                  Text(bp)
                    .fontFamily('monospace')
                    .fontSize(11)
                    .fontColor(this.palette.accentText)
                  HermeshSymbol({
                    name: 'xmark',
                    sizeVp: 10,
                    color: this.palette.accentText,
                  })
                }
                .backgroundColor(this.palette.brandAccentSoft)
                .borderRadius(6)
                .padding({ left: 8, right: 7, top: 4, bottom: 4 })
                .margin({ right: 6, bottom: 6 })
                .onClick(() => {
                  triggerLightHaptic();
                  this.removeExBypassChip(bp);
                })
              },
              (bp: string) => `ex-bp-${bp}`
            )
          }
          .width('100%')

          TextInput({
            text: this.exBypassDraft,
            placeholder: this.exBypass.length === 0 ? L('Add host or CIDR…') : L('Add…'),
          })
            .height(38)
            .fontFamily('monospace')
            .placeholderFont({ size: 12, family: 'sans-serif' })
            .fontSize(12)
            .fontColor(this.palette.ink)
            .backgroundColor(this.palette.bg)
            .borderRadius(10)
            .onChange((v: string) => {
              this.exBypassDraft = v;
              if (v.includes(',') || v.includes('，') || v.includes(';') || v.includes(' ')) {
                this.flushExBypass();
              }
            })
            .onSubmit(() => {
              this.flushExBypass();
            })
        }
        .width('100%')

        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(14)
            .onClick(() => {
              this.editingExceptionAgent = '';
            })
          Button(L('Save'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              this.saveExceptionCustom();
            })
        }
        .width('100%')
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 10. Projects List & Project / Project Group Detail (`Projects`, `Project`) ---

@Component
struct ProjectsRouteView {
  @Prop machineId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State confirmRemoveProject: ProjectDto | null = null;

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private machineProjects(): Array<ProjectDto> {
    const out: Array<ProjectDto> = [];
    for (let i = 0; i < this.world.projects.length; i++) {
      if (this.world.projects[i].machineId === this.machineId) {
        out.push(this.world.projects[i]);
      }
    }
    out.sort((a: ProjectDto, b: ProjectDto) => a.projectId.localeCompare(b.projectId));
    return out;
  }

  private containingGroup(projectId: string): ProjectDto | null {
    const list: Array<ProjectDto> = this.machineProjects();
    for (let i = 0; i < list.length; i++) {
      if (list[i].isGroup && list[i].memberIds.includes(projectId)) {
        return list[i];
      }
    }
    return null;
  }

  private openProjectDetail(p: ProjectDto): void {
    const r: AppRouteEntry = createRouteEntry('Project', p.projectId, this.machineId);
    r.projectId = p.projectId;
    AppStore.instance.pushRoute(r);
  }

  private findProjectById(projectId: string): ProjectDto | null {
    const list: Array<ProjectDto> = this.machineProjects();
    for (let i = 0; i < list.length; i++) {
      if (list[i].projectId === projectId) return list[i];
    }
    return null;
  }

  @Builder
  renderProjectRowContextMenu(projectId: string) {
    Menu() {
      MenuItem({ content: L('Remove') })
        .onClick(() => {
          const p: ProjectDto | null = this.findProjectById(projectId);
          if (p === null) return;
          triggerLightHaptic();
          const g: ProjectDto | null = !p.isGroup ? this.containingGroup(p.projectId) : null;
          if (g !== null) {
            AppStore.instance.showToast(
              L(
                '“%@” is in project group “%@”: take it out of the group first.',
                p.projectId,
                g.projectId
              )
            );
            return;
          }
          this.confirmRemoveProject = p;
        })
    }
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: L('Projects'),
          forceBack: true,
          palette: this.palette,
        })

        Scroll() {
          Column({ space: 16 }) {
            Column() {
              if (this.machineProjects().length === 0) {
                Row({ space: 10 }) {
                  FolderBadgeIconView({
                    sizeVp: 22,
                    color: this.palette.inkTertiary,
                    badge: '',
                    cutoutHex: this.palette.surface,
                  })
                  Text(L('No projects yet'))
                    .fontSize(14)
                    .fontColor(this.palette.inkSecondary)
                }
                .padding(16)
                .width('100%')
              } else {
                ForEach(
                  this.machineProjects(),
                  (p: ProjectDto, idx: number) => {
                    Column() {
                      if (idx > 0) {
                        Row()
                          .width('100%')
                          .height(0.5)
                          .backgroundColor(this.palette.separator)
                          .margin({ left: 56 })
                      }
                      Row({ space: 12 }) {
                        if (p.isGroup) {
                          Stack({ alignContent: Alignment.Center }) {
                            HermeshSymbol({
                              name: 'square.stack.3d.up',
                              sizeVp: 16,
                              color: this.palette.brandAccent,
                            })
                          }
                          .width(28)
                          .height(28)
                          .borderRadius(8)
                          .backgroundColor(this.palette.brandAccentSoft)
                        } else {
                          Stack({ alignContent: Alignment.Center }) {
                            FolderBadgeIconView({
                              sizeVp: 22,
                              color: this.palette.brandAccent,
                              badge: p.repoUrl.length > 0 || p.useWorktree ? 'git' : '',
                              cutoutHex: this.palette.surface,
                            })
                          }
                          .width(28)
                          .height(28)
                        }

                        Column({ space: 2 }) {
                          Text(p.projectId)
                            .fontSize(15)
                            .fontWeight(FontWeight.Medium)
                            .fontColor(this.palette.ink)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                          Text(p.isGroup && p.path.length === 0 ? p.memberIds.join(', ') : p.path)
                            .fontFamily('monospace')
                            .fontSize(11.5)
                            .fontColor(this.palette.inkSecondary)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)

                        Text(
                          p.isGroup
                            ? L('%lld repositories', p.memberIds.length)
                            : p.useWorktree
                              ? L('Separate worktree')
                              : L('In place')
                        )
                          .fontSize(12.5)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')

                        HermeshSymbol({
                          name: 'chevron.right',
                          sizeVp: 14,
                          color: this.palette.inkTertiary,
                        })
                      }
                      .width('100%')
                      .constraintSize({ minHeight: 54 })
                      .padding({ left: 16, right: 16, top: 10, bottom: 10 })
                      .onClick(() => {
                        triggerLightHaptic();
                        this.openProjectDetail(p);
                      })
                      .bindContextMenu(
                        this.renderProjectRowContextMenu(p.projectId),
                        ResponseType.LongPress
                      )
                    }
                  },
                  (p: ProjectDto) =>
                    `prj-${p.projectId}-${p.useWorktree}-${p.isGroup}-${p.memberIds.join(',')}-${this.palette.isDark}`
                )
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              L(
                'Every signed-in agent provider here can work in these projects; to limit an agent, change its scope in Access.'
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            // Add Project & New Project Group Buttons
            Column({ space: 10 }) {
              Button(L('Add Project…'))
                .width('100%')
                .height(46)
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .backgroundColor(this.palette.brandAccent)
                .fontColor('#FFFFFF')
                .borderRadius(14)
                .enabled(this.findMachine()?.online === true)
                .opacity(this.findMachine()?.online === true ? 1 : 0.45)
                .onClick(() => {
                  triggerLightHaptic();
                  AppStore.instance.openSheet(createSheetEntry('AddProject', this.machineId, this.machineId));
                })

              Row({ space: 8 }) {
                HermeshSymbol({
                  name: 'square.stack.3d.up',
                  sizeVp: 16,
                  color: this.palette.brandAccent,
                })
                Text(L('New Project Group…'))
                  .fontSize(14.5)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.palette.ink)
              }
              .width('100%')
              .height(46)
              .justifyContent(FlexAlign.Center)
              .backgroundColor(this.palette.surface)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .enabled(this.findMachine()?.online === true)
              .opacity(this.findMachine()?.online === true ? 1 : 0.45)
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openSheet(createSheetEntry('AddGroup', this.machineId, this.machineId));
              })
            }
            .width('100%')
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 14, bottom: 32 })
        }
        .align(Alignment.Top)
        .width('100%')
        .layoutWeight(1)
      }
      .width('100%')
      .height('100%')

      if (this.confirmRemoveProject !== null) {
        this.renderRemoveModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderRemoveModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.confirmRemoveProject = null;
        })

      Column({ space: 12 }) {
        Text(
          this.confirmRemoveProject!.isGroup
            ? L('Remove project group “%@”?', this.confirmRemoveProject!.projectId)
            : L('Remove project “%@”?', this.confirmRemoveProject!.projectId)
        )
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.confirmRemoveProject!.isGroup
            ? L('Its repositories stay projects of this environment, and the sessions it already has are kept.')
            : L('The directory itself isn’t deleted; agents can no longer start sessions there.')
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('Remove'))
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            const target: ProjectDto | null = this.confirmRemoveProject;
            this.confirmRemoveProject = null;
            const eng = AppStore.instance.getEngine();
            if (eng !== null && target !== null) {
              AppStore.instance.expectInAppSigning();
              eng.removeProject(this.machineId, target.projectId).catch((e: Error) => {
                AppStore.instance.showProblem(e.message);
              });
            }
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.confirmRemoveProject = null;
          })
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

@Component
struct ProjectDetailRouteView {
  @Prop machineId: string = '';
  @Prop projectId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State groupDescDraft: string = '';
  @State defaultMemberIds: Array<string> = [];
  @State descInitialized: boolean = false;
  @State showAddRepoModal: boolean = false;
  @State showConfirmRemove: boolean = false;

  aboutToAppear(): void {
    this.syncGroupFields();
  }

  private findMachine(): MachineDto | null {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) return this.world.machines[i];
    }
    return null;
  }

  private findProject(): ProjectDto | null {
    for (let i = 0; i < this.world.projects.length; i++) {
      const p: ProjectDto = this.world.projects[i];
      if (p.machineId === this.machineId && p.projectId === this.projectId) {
        return p;
      }
    }
    return null;
  }

  private mustProject(): ProjectDto {
    return this.findProject()!;
  }

  private containingGroup(projectId: string): ProjectDto | null {
    for (let i = 0; i < this.world.projects.length; i++) {
      const g: ProjectDto = this.world.projects[i];
      if (g.machineId === this.machineId && g.isGroup && g.memberIds.includes(projectId)) {
        return g;
      }
    }
    return null;
  }

  private findMemberProject(pid: string): ProjectDto | null {
    for (let i = 0; i < this.world.projects.length; i++) {
      const p: ProjectDto = this.world.projects[i];
      if (p.machineId === this.machineId && p.projectId === pid) return p;
    }
    return null;
  }

  private syncGroupFields(): void {
    const p: ProjectDto | null = this.findProject();
    if (p === null || !p.isGroup || this.descInitialized) return;
    this.descInitialized = true;
    this.groupDescDraft = p.description;
    const defs: Array<string> = [];
    for (let i = 0; i < p.memberIds.length; i++) defs.push(p.memberIds[i]);
    this.defaultMemberIds = defs;
  }

  private setWorkspaceMode(p: ProjectDto, useWorktree: boolean): void {
    if (p.useWorktree === useWorktree) return;
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    AppStore.instance.expectInAppSigning();
    eng
      .saveProjectConfig(
        this.machineId,
        p.projectId,
        p.path,
        useWorktree,
        useWorktree ? p.defaultBranch : '',
        p.description
      )
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private addableReposForGroup(g: ProjectDto): Array<ProjectDto> {
    const out: Array<ProjectDto> = [];
    const prefix: string =
      g.path.length === 0 ? '' : g.path.endsWith('/') ? g.path : `${g.path}/`;
    for (let i = 0; i < this.world.projects.length; i++) {
      const p: ProjectDto = this.world.projects[i];
      if (p.machineId !== this.machineId || p.isGroup) continue;
      if (g.memberIds.includes(p.projectId)) continue;
      if (prefix.length > 0 && !p.path.startsWith(prefix)) continue;
      out.push(p);
    }
    out.sort((a: ProjectDto, b: ProjectDto) => a.projectId.localeCompare(b.projectId));
    return out;
  }

  private saveGroupConfig(g: ProjectDto, nextMembers: Array<string>, nextDefaults: Array<string>): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    this.defaultMemberIds = nextDefaults;
    AppStore.instance.expectInAppSigning();
    eng
      .saveProjectGroupConfig(
        this.machineId,
        g.projectId,
        g.path,
        this.groupDescDraft.trim(),
        nextMembers,
        nextDefaults
      )
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private toggleMemberDefault(g: ProjectDto, memberId: string, includeByDefault: boolean): void {
    const activeDefaults: Array<string> =
      this.defaultMemberIds.length > 0 ? this.defaultMemberIds : g.memberIds;
    if (!includeByDefault && activeDefaults.length <= 1 && activeDefaults.includes(memberId)) {
      return;
    }
    const next: Array<string> = [];
    for (let i = 0; i < g.memberIds.length; i++) {
      const id: string = g.memberIds[i];
      if (id === memberId) {
        if (includeByDefault) next.push(id);
      } else if (activeDefaults.includes(id)) {
        next.push(id);
      }
    }
    this.saveGroupConfig(g, g.memberIds, next);
  }

  private removeMemberFromGroup(g: ProjectDto, memberId: string): void {
    if (g.memberIds.length <= 2) return;
    const nextMembers: Array<string> = [];
    const nextDefaults: Array<string> = [];
    const activeDefaults: Array<string> =
      this.defaultMemberIds.length > 0 ? this.defaultMemberIds : g.memberIds;
    for (let i = 0; i < g.memberIds.length; i++) {
      const id: string = g.memberIds[i];
      if (id !== memberId) {
        nextMembers.push(id);
        if (activeDefaults.includes(id)) nextDefaults.push(id);
      }
    }
    if (nextDefaults.length === 0 && nextMembers.length > 0) {
      nextDefaults.push(nextMembers[0]);
    }
    this.saveGroupConfig(g, nextMembers, nextDefaults);
  }

  private addMemberToGroup(g: ProjectDto, memberId: string): void {
    const nextMembers: Array<string> = [];
    for (let i = 0; i < g.memberIds.length; i++) nextMembers.push(g.memberIds[i]);
    if (!nextMembers.includes(memberId)) nextMembers.push(memberId);
    const nextDefaults: Array<string> = [];
    const activeDefaults: Array<string> =
      this.defaultMemberIds.length > 0 ? this.defaultMemberIds : g.memberIds;
    for (let i = 0; i < activeDefaults.length; i++) nextDefaults.push(activeDefaults[i]);
    if (!nextDefaults.includes(memberId)) nextDefaults.push(memberId);
    this.showAddRepoModal = false;
    this.saveGroupConfig(g, nextMembers, nextDefaults);
  }

  private isMemberOnByDefault(g: ProjectDto, memberId: string): boolean {
    if (this.defaultMemberIds.length === 0) return true;
    return this.defaultMemberIds.includes(memberId);
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: this.projectId,
          forceBack: true,
          palette: this.palette,
        })

        if (this.findProject() === null) {
          Column({ space: 12 }) {
            FolderBadgeIconView({
              sizeVp: 34,
              color: this.palette.inkTertiary,
              badge: '',
              cutoutHex: this.palette.bg,
            })
            Text(L('This project is gone'))
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (this.findProject()!.isGroup) {
          this.renderProjectGroupBody()
        } else {
          this.renderSingleProjectBody()
        }
      }
      .width('100%')
      .height('100%')

      if (this.showAddRepoModal && this.findProject() !== null) {
        this.renderAddRepoSheet()
      }

      if (this.showConfirmRemove && this.findProject() !== null) {
        this.renderConfirmRemoveModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSingleProjectBody() {
    Scroll() {
      Column({ space: 16 }) {
        Column({ space: 8 }) {
          Text(L('Path'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
          Row({ space: 12 }) {
            FolderBadgeIconView({
              sizeVp: 22,
              color: this.palette.brandAccent,
              badge:
                this.mustProject().repoUrl.length > 0 || this.mustProject().useWorktree
                  ? 'git'
                  : '',
              cutoutHex: this.palette.surface,
            })
            Text(this.mustProject().path)
              .fontFamily('monospace')
              .fontSize(13)
              .fontColor(this.palette.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 13, bottom: 13 })
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }
        .width('100%')

        Column({ space: 8 }) {
          Text(L('How Agents Work'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')

          Column() {
            Row({ space: 8 }) {
              Text(L('Separate Worktree: Each Session on Its Own Branch'))
                .fontSize(14.5)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              if (this.mustProject().useWorktree) {
                HermeshSymbol({
                  name: 'checkmark',
                  sizeVp: 16,
                  color: this.palette.brandAccent,
                })
              }
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .onClick(() => {
              const p: ProjectDto | null = this.findProject();
              if (p !== null && this.findMachine()?.online === true) {
                triggerLightHaptic();
                this.setWorkspaceMode(p, true);
              }
            })

            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })

            Row({ space: 8 }) {
              Text(L('In Place: Change This Folder Directly'))
                .fontSize(14.5)
                .fontColor(this.palette.ink)
                .layoutWeight(1)
              if (!this.mustProject().useWorktree) {
                HermeshSymbol({
                  name: 'checkmark',
                  sizeVp: 16,
                  color: this.palette.brandAccent,
                })
              }
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .onClick(() => {
              const p: ProjectDto | null = this.findProject();
              if (p !== null && this.findMachine()?.online === true) {
                triggerLightHaptic();
                this.setWorkspaceMode(p, false);
              }
            })
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })
        }
        .width('100%')

        if (!this.mustProject().useWorktree && this.mustProject().repoUrl.length === 0) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'square.stack.3d.up',
              sizeVp: 16,
              color: this.palette.brandAccent,
            })
            Text(L('Make It a Project Group…'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
          }
          .width('100%')
          .height(46)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.surface)
          .borderRadius(14)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .enabled(this.findMachine()?.online === true)
          .opacity(this.findMachine()?.online === true ? 1 : 0.45)
          .onClick(() => {
            const p: ProjectDto | null = this.findProject();
            if (p !== null && this.findMachine()?.online === true) {
              triggerLightHaptic();
              const s: AppSheetEntry = createSheetEntry('AddGroup', this.machineId, this.machineId);
              s.extra = p.path;
              s.secondExtra = p.projectId;
              AppStore.instance.openSheet(s);
            }
          })
        }

        Column({ space: 8 }) {
          Button(L('Remove Project…'))
            .width('100%')
            .height(46)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(14)
            .onClick(() => {
              const p: ProjectDto | null = this.findProject();
              if (p === null) return;
              const g: ProjectDto | null = this.containingGroup(p.projectId);
              if (g !== null) {
                AppStore.instance.showToast(
                  L(
                    '“%@” is in project group “%@”: take it out of the group first.',
                    p.projectId,
                    g.projectId
                  )
                );
                return;
              }
              this.showConfirmRemove = true;
            })

          Text(L('The directory itself isn’t deleted; agents can no longer start sessions there.'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')
      }
      .width('100%')
      .padding(16)
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderProjectGroupBody() {
    Scroll() {
      Column({ space: 16 }) {
        Column() {
          Row({ space: 8 }) {
            Text(L('Root Folder'))
              .fontSize(15)
              .fontColor(this.palette.ink)
            Blank()
            if (this.mustProject().path.length > 0) {
              Text(this.mustProject().path)
                .fontFamily('monospace')
                .fontSize(12.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            } else {
              Text(L('None'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .maxLines(1)
            }
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })

          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 16 })

          Row({ space: 8 }) {
            TextInput({ text: this.groupDescDraft, placeholder: L('Description') })
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
              .fontColor(this.palette.ink)
              .backgroundColor(this.palette.surfaceElevated)
              .borderRadius(10)
              .onChange((v: string) => {
                this.groupDescDraft = v;
              })
              .onSubmit(() => {
                const g: ProjectDto | null = this.findProject();
                if (g !== null) {
                  this.saveGroupConfig(
                    g,
                    g.memberIds,
                    this.defaultMemberIds.length > 0 ? this.defaultMemberIds : g.memberIds
                  );
                }
              })

            Button(L('Save'))
              .height(36)
              .padding({ left: 15, right: 15 })
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(14)
              .enabled(this.findMachine()?.online === true)
              .onClick(() => {
                const g: ProjectDto | null = this.findProject();
                if (g !== null) {
                  triggerLightHaptic();
                  this.saveGroupConfig(
                    g,
                    g.memberIds,
                    this.defaultMemberIds.length > 0 ? this.defaultMemberIds : g.memberIds
                  );
                }
              })
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 10, bottom: 12 })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        // Repositories in Group
        Column({ space: 8 }) {
          Row() {
            Text(L('Repositories'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)
            Text(L('In New Sessions'))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .padding({ left: 4, right: 4 })

          Column() {
            ForEach(
              this.mustProject().memberIds,
              (memberId: string, idx: number) => {
                Column() {
                  if (idx > 0) {
                    Row()
                      .width('100%')
                      .height(0.5)
                      .backgroundColor(this.palette.separator)
                      .margin({ left: 48 })
                  }
                  Row({ space: 10 }) {
                    FolderBadgeIconView({
                      sizeVp: 20,
                      color: this.palette.brandAccent,
                      badge: 'git',
                      cutoutHex: this.palette.surface,
                    })

                    Column({ space: 2 }) {
                      Text(memberId)
                        .fontSize(15)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.ink)
                      if (this.findMemberProject(memberId) !== null) {
                        Text(this.findMemberProject(memberId)!.path)
                          .fontFamily('monospace')
                          .fontSize(11.5)
                          .fontColor(this.palette.inkSecondary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    if (this.mustProject().memberIds.length > 2) {
                      Text(L('Take Out'))
                        .fontSize(12.5)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.palette.danger)
                        .padding({ left: 6, right: 6, top: 4, bottom: 4 })
                        .onClick(() => {
                          const g: ProjectDto | null = this.findProject();
                          if (g !== null) {
                            triggerLightHaptic();
                            this.removeMemberFromGroup(g, memberId);
                          }
                        })
                    }

                    Toggle({
                      type: ToggleType.Switch,
                      isOn: this.isMemberOnByDefault(this.mustProject(), memberId),
                    })
                      .selectedColor(this.palette.brandAccent)
                      .enabled(this.findMachine()?.online === true)
                      .onChange((isOn: boolean) => {
                        const g: ProjectDto | null = this.findProject();
                        if (g === null || isOn === this.isMemberOnByDefault(g, memberId)) return;
                        this.toggleMemberDefault(g, memberId, isOn);
                      })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: 52 })
                  .padding({ left: 16, right: 16, top: 10, bottom: 10 })
                }
              },
              (memberId: string) =>
                `gm-${memberId}-${this.isMemberOnByDefault(this.mustProject(), memberId)}-${this.mustProject().memberIds.length}-${this.palette.isDark}`
            )

            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })

            Row({ space: 8 }) {
              HermeshSymbol({
                name: 'plus',
                sizeVp: 15,
                color:
                  this.addableReposForGroup(this.mustProject()).length > 0 &&
                    this.findMachine()?.online === true
                    ? this.palette.brandAccent
                    : this.palette.inkTertiary,
              })
              Text(L('Add Repository…'))
                .fontSize(14.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(
                  this.addableReposForGroup(this.mustProject()).length > 0 &&
                    this.findMachine()?.online === true
                    ? this.palette.brandAccent
                    : this.palette.inkTertiary
                )
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .onClick(() => {
              if (
                this.addableReposForGroup(this.mustProject()).length > 0 &&
                this.findMachine()?.online === true
              ) {
                triggerLightHaptic();
                this.showAddRepoModal = true;
              }
            })
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(L('Changes apply to sessions started from now on. A group keeps at least two repositories.'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        Button(L('Remove Project Group…'))
          .width('100%')
          .height(46)
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.dangerSoft)
          .fontColor(this.palette.danger)
          .borderRadius(14)
          .onClick(() => {
            triggerLightHaptic();
            this.showConfirmRemove = true;
          })
      }
      .width('100%')
      .padding(16)
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderAddRepoSheet() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showAddRepoModal = false;
        })

      Column({ space: 12 }) {
        Row() {
          Text(L('Add Repository…'))
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.showAddRepoModal = false;
          })
        }
        .width('100%')

        Column() {
          ForEach(
            this.addableReposForGroup(this.mustProject()),
            (repo: ProjectDto, idx: number) => {
              Column() {
                if (idx > 0) {
                  Row()
                    .width('100%')
                    .height(0.5)
                    .backgroundColor(this.palette.separator)
                    .margin({ left: 44 })
                }
                Row({ space: 10 }) {
                  FolderBadgeIconView({
                    sizeVp: 20,
                    color: this.palette.brandAccent,
                    badge: 'git',
                    cutoutHex: this.palette.surfaceElevated,
                  })
                  Column({ space: 2 }) {
                    Text(repo.projectId)
                      .fontSize(14.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                    Text(repo.path)
                      .fontFamily('monospace')
                      .fontSize(11.5)
                      .fontColor(this.palette.inkSecondary)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)
                }
                .width('100%')
                .constraintSize({ minHeight: 48 })
                .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                .onClick(() => {
                  const g: ProjectDto | null = this.findProject();
                  if (g !== null) {
                    triggerLightHaptic();
                    this.addMemberToGroup(g, repo.projectId);
                  }
                })
              }
            },
            (repo: ProjectDto) => `add-repo-${repo.projectId}-${this.palette.isDark}`
          )
        }
        .width('100%')
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(14)
        .clip(true)
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(18)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderConfirmRemoveModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showConfirmRemove = false;
        })

      Column({ space: 12 }) {
        Text(
          this.mustProject().isGroup
            ? L('Remove project group “%@”?', this.mustProject().projectId)
            : L('Remove project “%@”?', this.mustProject().projectId)
        )
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.mustProject().isGroup
            ? L('Its repositories stay projects of this environment, and the sessions it already has are kept.')
            : L('The directory itself isn’t deleted; agents can no longer start sessions there.')
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('Remove'))
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            const targetId: string = this.projectId;
            this.showConfirmRemove = false;
            const eng = AppStore.instance.getEngine();
            if (eng !== null) {
              AppStore.instance.expectInAppSigning();
              eng
                .removeProject(this.machineId, targetId)
                .then(() => {
                  AppStore.instance.popRoute();
                })
                .catch((e: Error) => {
                  AppStore.instance.showProblem(e.message);
                });
            }
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showConfirmRemove = false;
          })
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 11. Environment Storage & Worktrees (`Storage`, `StorageProject`) ---

@Component
struct StorageRouteView {
  @Prop machineId: string = '';
  @Prop scopedProjectId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State storage: MachineStorageViewDto | null = null;
  @State loading: boolean = true;
  @State refreshing: boolean = false;
  @State loadError: string = '';
  @State filterMode: string = 'all'; // 'all' | 'clean' | 'review'
  @State projectFilter: string = 'all';
  @State selectMode: boolean = false;
  @State selectedIds: Array<string> = [];

  @State showCleanIdleDialog: boolean = false;
  @State showCleanCacheDialog: boolean = false;
  @State showBatchForceDialog: boolean = false;
  @State detailWorkspace: MachineWorkspaceItemDto | null = null;
  @State forceConfirmWorkspace: MachineWorkspaceItemDto | null = null;

  private pollTimerId: number = -1;
  private alive: boolean = true;

  aboutToAppear(): void {
    this.alive = true;
    if (this.scopedProjectId.length > 0) {
      this.projectFilter = this.scopedProjectId;
    }
    this.initialMeasure();
  }

  aboutToDisappear(): void {
    this.alive = false;
    this.stopCleanupPoll();
  }

  private mustStorage(): MachineStorageViewDto {
    return this.storage!;
  }

  private machineName(): string {
    for (let i = 0; i < this.world.machines.length; i++) {
      if (this.world.machines[i].machineId === this.machineId) {
        return this.world.machines[i].name;
      }
    }
    return '';
  }

  private stopCleanupPoll(): void {
    if (this.pollTimerId >= 0) {
      clearInterval(this.pollTimerId);
      this.pollTimerId = -1;
    }
  }

  private syncCleanupPoll(): void {
    const active: boolean =
      this.storage !== null && isStorageCleanupRunning(this.storage.cleanup);
    if (active && this.pollTimerId < 0 && this.alive) {
      this.pollTimerId = setInterval(() => {
        if (!this.alive) {
          this.stopCleanupPoll();
          return;
        }
        this.fetchStorage(true);
      }, 550);
    } else if (!active && this.pollTimerId >= 0) {
      this.stopCleanupPoll();
    }
  }

  private initialMeasure(): void {
    this.fetchStorage(true, () => {
      if (this.storage === null) {
        this.fetchStorage(false);
        return;
      }
      const ageSec: number = Math.floor(Date.now() / 1000) - this.storage.scannedAtSec;
      if (ageSec > 60 && !isStorageCleanupRunning(this.storage.cleanup)) {
        this.fetchStorage(false);
      }
    });
  }

  private fetchStorage(cached: boolean, onDone: () => void = () => {}): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) {
      this.loading = false;
      return;
    }
    if (!cached && this.storage !== null) {
      this.refreshing = true;
    }
    eng
      .loadMachineStorage(this.machineId, cached)
      .then((res: MachineStorageViewDto) => {
        if (!this.alive) return;
        this.storage = res;
        this.loadError = '';
        this.loading = false;
        this.refreshing = false;
        this.syncCleanupPoll();
        onDone();
      })
      .catch((e: Error) => {
        if (!this.alive) return;
        this.loadError = e.message;
        this.loading = false;
        this.refreshing = false;
        onDone();
      });
  }

  private allWorkspaces(): Array<MachineWorkspaceItemDto> {
    if (this.storage === null) return [];
    if (this.scopedProjectId.length === 0) return this.storage.workspaces;
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < this.storage.workspaces.length; i++) {
      if (this.storage.workspaces[i].projectId === this.scopedProjectId) {
        out.push(this.storage.workspaces[i]);
      }
    }
    return out;
  }

  private cleanWorkspaces(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      if (all[i].blockReason.length === 0) out.push(all[i]);
    }
    return out;
  }

  private idleReviewWorkspaces(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      const b: string = all[i].blockReason;
      if (b === 'changes' || b === 'local_files') out.push(all[i]);
    }
    return out;
  }

  private idleWorkspaces(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      const b: string = all[i].blockReason;
      if (b.length === 0 || b === 'changes' || b === 'local_files') out.push(all[i]);
    }
    return out;
  }

  private filteredWorkspaces(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      const w: MachineWorkspaceItemDto = all[i];
      if (this.projectFilter !== 'all' && w.projectId !== this.projectFilter) continue;
      if (this.filterMode === 'clean' && w.blockReason.length > 0) continue;
      if (
        this.filterMode === 'review' &&
        w.blockReason !== 'changes' &&
        w.blockReason !== 'local_files' &&
        w.blockReason !== 'unverified'
      ) {
        continue;
      }
      out.push(w);
    }
    return out;
  }

  private distinctProjects(): Array<string> {
    const out: Array<string> = [];
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    for (let i = 0; i < all.length; i++) {
      const pid: string = all[i].projectId;
      if (pid.length > 0 && !out.includes(pid)) out.push(pid);
    }
    return out;
  }

  private sumBytes(items: Array<MachineWorkspaceItemDto>): number {
    let total: number = 0;
    for (let i = 0; i < items.length; i++) total += items[i].sizeBytes;
    return total;
  }

  private worktreeSubtitle(w: MachineWorkspaceItemDto): string {
    if (w.blockReason === 'busy') return L('Task in progress');
    if (w.blockReason === 'changes') {
      return w.blockPath.length > 0
        ? `${L('Uncommitted changes')} · ${w.blockPath}`
        : L('Uncommitted changes');
    }
    if (w.blockReason === 'local_files') {
      return w.blockPath.length > 0 ? `${L('Local files')} · ${w.blockPath}` : L('Local files');
    }
    if (w.blockReason === 'unverified') return L('Unverified directory');
    return w.lastActiveSec > 0 ? formatDateTime(w.lastActiveSec) : w.branch;
  }

  private worktreeDetailExplanation(w: MachineWorkspaceItemDto): string {
    if (w.blockReason.length === 0) {
      return L(
        'No uncommitted changes or local ignored files. Releasing frees disk space while keeping the conversation and Git branch intact.'
      );
    }
    if (w.blockReason === 'busy') {
      return L('This task is currently running. Wait for it to finish before releasing its worktree.');
    }
    if (w.blockReason === 'changes') {
      return w.blockPath.length === 0
        ? L(
            'Contains uncommitted changes. Open the session to commit them first, or force-release if they are no longer needed.'
          )
        : L(
            'Contains uncommitted changes (%@). Open the session to commit them first, or force-release if they are no longer needed.',
            w.blockPath
          );
    }
    if (w.blockReason === 'local_files') {
      return w.blockPath.length === 0
        ? L('Contains untracked local configuration files skipped by automatic cleanup.')
        : L('Contains local ignored files (%@) skipped by automatic cleanup.', w.blockPath);
    }
    return L(
      'Residual folder inside the managed worktrees directory without a valid Git worktree link. You can delete it permanently to reclaim space.'
    );
  }

  private cleanIdleModalBody(): string {
    const clean: Array<MachineWorkspaceItemDto> = this.cleanWorkspaces();
    const reviewIdle: Array<MachineWorkspaceItemDto> = this.idleReviewWorkspaces();
    if (clean.length > 0 && reviewIdle.length > 0) {
      return L(
        'Unmodified worktrees restore from their branches on the next message. Force-releasing all idle worktrees also removes %lld with local files or uncommitted changes that can’t be recovered.',
        reviewIdle.length
      );
    }
    if (reviewIdle.length > 0) {
      return L(
        'Force-releases %lld worktrees (%@). Ignored local files or uncommitted changes inside them can’t be recovered; conversations and Git branches stay.',
        reviewIdle.length,
        formatBytesText(this.sumBytes(reviewIdle))
      );
    }
    return L(
      'Frees %@ in the background. Conversations and Git branches stay; restored on the next message.',
      formatBytesText(this.sumBytes(clean))
    );
  }

  private releaseTargets(
    targets: Array<MachineWorkspaceItemDto>,
    force: boolean,
    compactData: boolean,
    cancel: boolean = false,
    allowUnverified: boolean = false
  ): void {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return;
    const ids: Array<string> = [];
    for (let i = 0; i < targets.length; i++) ids.push(targets[i].sessionId);
    eng
      .releaseMachineWorkspaces(this.machineId, ids, force, compactData, cancel, allowUnverified)
      .then(() => {
        this.fetchStorage(true);
      })
      .catch((e: Error) => {
        AppStore.instance.showProblem(e.message);
      });
  }

  private toggleSelected(sessionId: string): void {
    if (this.selectedIds.includes(sessionId)) {
      const next: Array<string> = [];
      for (let i = 0; i < this.selectedIds.length; i++) {
        if (this.selectedIds[i] !== sessionId) next.push(this.selectedIds[i]);
      }
      this.selectedIds = next;
    } else {
      const next: Array<string> = [];
      for (let i = 0; i < this.selectedIds.length; i++) next.push(this.selectedIds[i]);
      next.push(sessionId);
      this.selectedIds = next;
    }
  }

  private selectedItems(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      if (all[i].blockReason !== 'busy' && this.selectedIds.includes(all[i].sessionId)) {
        out.push(all[i]);
      }
    }
    return out;
  }

  private commitBatchRelease(): void {
    const picked: Array<MachineWorkspaceItemDto> = this.selectedItems();
    if (picked.length === 0) return;
    let needsForce: boolean = false;
    let needsUnverified: boolean = false;
    for (let i = 0; i < picked.length; i++) {
      if (picked[i].blockReason.length > 0) needsForce = true;
      if (picked[i].blockReason === 'unverified') needsUnverified = true;
    }
    this.selectedIds = [];
    this.selectMode = false;
    this.showBatchForceDialog = false;
    this.releaseTargets(picked, needsForce, false, false, needsUnverified);
  }

  private cleanupPhaseHeading(c: StorageCleanupDto): string {
    if (c.phase === 'compacting_data') return L('Cleaning cache, logs & database…');
    if (c.phase === 'purging_disk') return L('Reclaiming disk space…');
    if (c.totalWorktrees > 0) {
      return L('Releasing worktrees (%lld/%lld)…', c.completedWorktrees, c.totalWorktrees);
    }
    return L('Releasing worktrees…');
  }

  private cleanupProgressPct(c: StorageCleanupDto): string {
    if (c.targetBytes > 0) {
      const pct: number = Math.min(100, Math.max(4, (c.freedBytes / c.targetBytes) * 100));
      return `${pct.toFixed(1)}%`;
    }
    if (c.totalWorktrees > 0) {
      const pct: number = Math.min(
        100,
        Math.max(4, (c.completedWorktrees / c.totalWorktrees) * 100)
      );
      return `${pct.toFixed(1)}%`;
    }
    return '35.0%';
  }

  private cleanupFooterText(st: MachineStorageViewDto): string {
    if (isStorageCleanupRunning(st.cleanup)) {
      return L('Continues in the background on “%@” even if you leave this page.', this.machineName());
    }
    if (st.cleanup !== null && st.cleanup.phase === 'completed' && st.cleanup.freedBytes > 0) {
      return L('Last background cleanup freed %@.', formatBytesText(st.cleanup.freedBytes));
    }
    if (st.cleanup !== null && st.cleanup.phase === 'failed' && st.cleanup.error.length > 0) {
      return st.cleanup.error;
    }
    return '';
  }

  private reviewOrUnverifiedWorkspaces(): Array<MachineWorkspaceItemDto> {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    const out: Array<MachineWorkspaceItemDto> = [];
    for (let i = 0; i < all.length; i++) {
      const b: string = all[i].blockReason;
      if (b === 'changes' || b === 'local_files' || b === 'unverified') {
        out.push(all[i]);
      }
    }
    return out;
  }

  private cleanOrBusyWorktreePct(st: MachineStorageViewDto): string {
    const allWt: number = this.sumBytes(st.workspaces);
    const revWt: number = this.sumBytes(this.reviewOrUnverifiedWorkspaces());
    const cleanWt: number = Math.max(0, allWt - revWt);
    const cap: number = Math.max(st.diskTotalBytes, allWt + st.dataTotalBytes + st.diskFreeBytes, 1);
    const pct: number = Math.min(82, Math.max(cleanWt > 0 ? 3.5 : 0, (cleanWt / cap) * 100));
    return `${pct.toFixed(1)}%`;
  }

  private reviewWorktreePct(st: MachineStorageViewDto): string {
    const allWt: number = this.sumBytes(st.workspaces);
    const revWt: number = this.sumBytes(this.reviewOrUnverifiedWorkspaces());
    const cap: number = Math.max(st.diskTotalBytes, allWt + st.dataTotalBytes + st.diskFreeBytes, 1);
    const pct: number = Math.min(45, Math.max(revWt > 0 ? 3 : 0, (revWt / cap) * 100));
    return `${pct.toFixed(1)}%`;
  }

  private dbPct(st: MachineStorageViewDto): string {
    const wt: number = this.sumBytes(st.workspaces);
    const cap: number = Math.max(st.diskTotalBytes, wt + st.dataTotalBytes + st.diskFreeBytes, 1);
    const dbBytes: number =
      st.databaseBytes > 0
        ? st.databaseBytes
        : Math.max(0, st.dataTotalBytes - st.blobsBytes - st.backupsAndLogsBytes);
    const pct: number = Math.min(45, Math.max(dbBytes > 0 ? 3 : 0, (dbBytes / cap) * 100));
    return `${pct.toFixed(1)}%`;
  }

  private cacheBlobsPct(st: MachineStorageViewDto): string {
    const wt: number = this.sumBytes(st.workspaces);
    const cap: number = Math.max(st.diskTotalBytes, wt + st.dataTotalBytes + st.diskFreeBytes, 1);
    const cacheBytes: number = st.blobsBytes + st.backupsAndLogsBytes;
    const pct: number = Math.min(40, Math.max(cacheBytes > 0 ? 2.5 : 0, (cacheBytes / cap) * 100));
    return `${pct.toFixed(1)}%`;
  }

  private otherDiskPct(st: MachineStorageViewDto): string {
    const wt: number = this.sumBytes(st.workspaces);
    const cap: number = Math.max(st.diskTotalBytes, wt + st.dataTotalBytes + st.diskFreeBytes, 1);
    const other: number = Math.max(0, st.diskTotalBytes - wt - st.dataTotalBytes - st.diskFreeBytes);
    const pct: number = Math.min(72, Math.max(0, (other / cap) * 100));
    return `${pct.toFixed(1)}%`;
  }

  private findWorkspaceById(sessionId: string): MachineWorkspaceItemDto | null {
    const all: Array<MachineWorkspaceItemDto> = this.allWorkspaces();
    for (let i = 0; i < all.length; i++) {
      if (all[i].sessionId === sessionId) return all[i];
    }
    return null;
  }

  private hasSessionInWorld(sessionId: string): boolean {
    for (let i = 0; i < this.world.sessions.length; i++) {
      if (this.world.sessions[i].sessionId === sessionId) return true;
    }
    return false;
  }

  @Builder
  renderWorktreeRowContextMenu(sessionId: string) {
    Menu() {
      if (
        this.findWorkspaceById(sessionId) !== null &&
        this.findWorkspaceById(sessionId)!.blockReason !== 'busy'
      ) {
        MenuItem({
          content:
            this.findWorkspaceById(sessionId)!.blockReason.length === 0
              ? L('Release')
              : this.findWorkspaceById(sessionId)!.blockReason === 'unverified'
                ? L('Delete…')
                : L('Force Release…'),
        })
          .onClick(() => {
            const w: MachineWorkspaceItemDto | null = this.findWorkspaceById(sessionId);
            if (w === null || w.blockReason === 'busy') return;
            triggerLightHaptic();
            if (w.blockReason.length === 0) {
              this.releaseTargets([w], false, false);
            } else {
              this.forceConfirmWorkspace = w;
            }
          })
      }
    }
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: this.scopedProjectId.length > 0 ? this.scopedProjectId : L('Storage'),
          forceBack: true,
          trailingText: L('Measure Again'),
          trailingDisabled: this.refreshing || this.loading,
          palette: this.palette,
          onTrailingClick: () => {
            this.fetchStorage(false);
          },
        })

        if (this.loading && this.storage === null) {
          Column({ space: 12 }) {
            MovingMarkView({
              sizeVp: 34,
              motion: 'pulse',
              isDark: this.palette.isDark,
            })
            Text(L('Measuring…'))
              .fontSize(14)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (this.storage !== null) {
          this.renderStorageContent()
        } else {
          Column() {
            Text(this.loadError)
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .padding(20)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        }

        if (this.selectMode) {
          this.renderBatchFooter()
        }
      }
      .width('100%')
      .height('100%')

      if (this.showCleanIdleDialog) {
        this.renderCleanIdleModal()
      }

      if (this.showCleanCacheDialog && this.storage !== null) {
        this.renderCleanCacheModal()
      }

      if (this.detailWorkspace !== null) {
        this.renderWorktreeDetailModal()
      }

      if (this.forceConfirmWorkspace !== null) {
        this.renderForceConfirmModal()
      }

      if (this.showBatchForceDialog) {
        this.renderBatchForceModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderStorageContent() {
    Scroll() {
      Column({ space: 16 }) {
        if (this.scopedProjectId.length === 0) {
          // Stacked Disk Usage Bar Card (iOS semantic segment colors: brandAccent #3D5BFF, amber #FF9500, indigo #5856D6, teal #0D9488, slate)
          Column({ space: 10 }) {
            Row() {
              Text(
                formatBytesText(
                  this.sumBytes(this.mustStorage().workspaces) + this.mustStorage().dataTotalBytes
                )
              )
                .fontSize(22)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.ink)
                .fontFeature('"tnum" 1')
              Blank()
              if (this.mustStorage().diskFreeBytes > 0) {
                Text(L('%@ available', formatBytesText(this.mustStorage().diskFreeBytes)))
                  .fontSize(13)
                  .fontColor(
                    this.mustStorage().diskFreeBytes < 5 * 1024 * 1024 * 1024
                      ? '#FF9500'
                      : this.palette.inkSecondary
                  )
                  .fontFeature('"tnum" 1')
              }
            }
            .width('100%')

            // Stacked Usage Bar
            Row({ space: 1.5 }) {
              if (
                this.sumBytes(this.mustStorage().workspaces) >
                this.sumBytes(this.reviewOrUnverifiedWorkspaces())
              ) {
                Row()
                  .width(this.cleanOrBusyWorktreePct(this.mustStorage()))
                  .height(10)
                  .backgroundColor(this.palette.brandAccent)
              }
              if (this.sumBytes(this.reviewOrUnverifiedWorkspaces()) > 0) {
                Row()
                  .width(this.reviewWorktreePct(this.mustStorage()))
                  .height(10)
                  .backgroundColor('#FF9500')
              }
              if (
                this.mustStorage().databaseBytes > 0 ||
                this.mustStorage().dataTotalBytes >
                  this.mustStorage().blobsBytes + this.mustStorage().backupsAndLogsBytes
              ) {
                Row()
                  .width(this.dbPct(this.mustStorage()))
                  .height(10)
                  .backgroundColor('#5856D6')
              }
              if (
                this.mustStorage().blobsBytes + this.mustStorage().backupsAndLogsBytes > 0
              ) {
                Row()
                  .width(this.cacheBlobsPct(this.mustStorage()))
                  .height(10)
                  .backgroundColor('#0D9488')
              }
              Row()
                .width(this.otherDiskPct(this.mustStorage()))
                .height(10)
                .backgroundColor(this.palette.isDark ? '#475569' : '#CBD5E1')
            }
            .width('100%')
            .height(10)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(5)
            .clip(true)

            Flex({ wrap: FlexWrap.Wrap }) {
              Row({ space: 5 }) {
                Row()
                  .width(8)
                  .height(8)
                  .borderRadius(4)
                  .backgroundColor(this.palette.brandAccent)
                Text(
                  L('Worktrees %@', formatBytesText(this.sumBytes(this.mustStorage().workspaces)))
                )
                  .fontSize(12)
                  .fontColor(this.palette.inkSecondary)
                  .fontFeature('"tnum" 1')
              }
              .margin({ right: 14, bottom: 4 })

              if (this.sumBytes(this.reviewOrUnverifiedWorkspaces()) > 0) {
                Row({ space: 5 }) {
                  Row()
                    .width(8)
                    .height(8)
                    .borderRadius(4)
                    .backgroundColor('#FF9500')
                  Text(
                    `${L('Review')} ${formatBytesText(
                      this.sumBytes(this.reviewOrUnverifiedWorkspaces())
                    )}`
                  )
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .fontFeature('"tnum" 1')
                }
                .margin({ right: 14, bottom: 4 })
              }

              if (this.mustStorage().dataTotalBytes > 0) {
                Row({ space: 5 }) {
                  Row()
                    .width(8)
                    .height(8)
                    .borderRadius(4)
                    .backgroundColor('#5856D6')
                  Text(L('Cache & DB %@', formatBytesText(this.mustStorage().dataTotalBytes)))
                    .fontSize(12)
                    .fontColor(this.palette.inkSecondary)
                    .fontFeature('"tnum" 1')
                }
                .margin({ right: 14, bottom: 4 })
              }
            }
            .width('100%')
          }
          .width('100%')
          .padding(16)
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          // Cleanup Actions + Live Cleanup Progress Card
          Column({ space: 8 }) {
            Column() {
              if (
                this.mustStorage().cleanup !== null &&
                isStorageCleanupRunning(this.mustStorage().cleanup)
              ) {
                Column({ space: 8 }) {
                  Row({ space: 8 }) {
                    LoadingProgress()
                      .width(16)
                      .height(16)
                      .color(this.palette.brandAccent)
                    Text(this.cleanupPhaseHeading(this.mustStorage().cleanup!))
                      .fontSize(13.5)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                      .fontFeature('"tnum" 1')
                      .layoutWeight(1)
                    if (this.mustStorage().cleanup!.phase === 'releasing_worktrees') {
                      Button(L('Stop'))
                        .height(28)
                        .padding({ left: 12, right: 12 })
                        .fontSize(11.5)
                        .fontWeight(FontWeight.Medium)
                        .backgroundColor(this.palette.surfaceElevated)
                        .fontColor(this.palette.ink)
                        .borderRadius(14)
                        .onClick(() => {
                          this.releaseTargets([], false, false, true, false);
                        })
                    }
                  }
                  .width('100%')

                  // Visual Horizontal Cleanup Progress Bar
                  Row() {
                    Row()
                      .width(this.cleanupProgressPct(this.mustStorage().cleanup!))
                      .height(6)
                      .borderRadius(3)
                      .backgroundColor(this.palette.brandAccent)
                  }
                  .width('100%')
                  .height(6)
                  .borderRadius(3)
                  .backgroundColor(this.palette.surfaceElevated)
                  .clip(true)

                  Row() {
                    Text(L('Freed %@', formatBytesText(this.mustStorage().cleanup!.freedBytes)))
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                      .fontFeature('"tnum" 1')
                    Blank()
                    if (this.mustStorage().cleanup!.currentTitle.length > 0) {
                      Text(this.mustStorage().cleanup!.currentTitle)
                        .fontSize(12)
                        .fontColor(this.palette.inkTertiary)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                    }
                  }
                  .width('100%')
                }
                .width('100%')
                .padding(16)
                .border({ width: { bottom: 0.5 }, color: this.palette.separator })
              }

              // Clean Idle Worktrees Row
              Row({ space: 8 }) {
                Text(L('Clean Idle Worktrees'))
                  .fontSize(15)
                  .fontColor(
                    this.idleWorkspaces().length > 0 &&
                      !isStorageCleanupRunning(this.mustStorage().cleanup)
                      ? this.palette.ink
                      : this.palette.inkTertiary
                  )
                  .layoutWeight(1)

                Text(
                  this.idleWorkspaces().length > 0
                    ? formatBytesText(
                        this.sumBytes(
                          this.cleanWorkspaces().length > 0
                            ? this.cleanWorkspaces()
                            : this.idleWorkspaces()
                        )
                      )
                    : L('Clean')
                )
                  .fontSize(13.5)
                  .fontColor(this.palette.inkSecondary)
                  .fontFeature('"tnum" 1')

                if (this.idleWorkspaces().length > 0) {
                  HermeshSymbol({
                    name: 'chevron.right',
                    sizeVp: 14,
                    color: this.palette.inkTertiary,
                  })
                }
              }
              .width('100%')
              .constraintSize({ minHeight: 50 })
              .padding({ left: 16, right: 16, top: 12, bottom: 12 })
              .onClick(() => {
                if (
                  this.idleWorkspaces().length > 0 &&
                  !isStorageCleanupRunning(this.mustStorage().cleanup)
                ) {
                  triggerLightHaptic();
                  this.showCleanIdleDialog = true;
                }
              })

              // Clean Cache & Logs Row
              if (this.mustStorage().dataTotalBytes > 0) {
                Row()
                  .width('100%')
                  .height(0.5)
                  .backgroundColor(this.palette.separator)
                  .margin({ left: 16 })

                Row({ space: 8 }) {
                  Column({ space: 2 }) {
                    Text(L('Clean Cache & Logs'))
                      .fontSize(15)
                      .fontColor(this.palette.ink)
                    Text(
                      L(
                        'DB %@ · Cache %@',
                        formatBytesText(this.mustStorage().databaseBytes),
                        formatBytesText(
                          this.mustStorage().blobsBytes + this.mustStorage().backupsAndLogsBytes
                        )
                      )
                    )
                      .fontSize(11.5)
                      .fontColor(this.palette.inkSecondary)
                      .fontFeature('"tnum" 1')

                    if (this.mustStorage().separateDisk && this.mustStorage().diskFreeBytes > 0) {
                      Text(
                        L('Data disk %@ available', formatBytesText(this.mustStorage().diskFreeBytes))
                      )
                        .fontSize(11)
                        .fontColor(
                          this.mustStorage().diskFreeBytes < 5 * 1024 * 1024 * 1024
                            ? '#FF9500'
                            : this.palette.inkTertiary
                        )
                        .fontFeature('"tnum" 1')
                    }
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  if (this.mustStorage().dataReclaimableBytes >= 4 * 1024 * 1024) {
                    Text(formatBytesText(this.mustStorage().dataReclaimableBytes))
                      .fontSize(13.5)
                      .fontColor(this.palette.inkSecondary)
                      .fontFeature('"tnum" 1')
                    HermeshSymbol({
                      name: 'chevron.right',
                      sizeVp: 14,
                      color: this.palette.inkTertiary,
                    })
                  } else {
                    Row({ space: 5 }) {
                      HermeshSymbol({
                        name: 'checkmark.circle.fill',
                        sizeVp: 15,
                        color: '#0D9488',
                      })
                      Text(L('Optimized'))
                        .fontSize(13)
                        .fontColor('#0D9488')
                    }
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: 54 })
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                .onClick(() => {
                  if (
                    this.mustStorage().dataReclaimableBytes >= 4 * 1024 * 1024 &&
                    !isStorageCleanupRunning(this.mustStorage().cleanup)
                  ) {
                    triggerLightHaptic();
                    this.showCleanCacheDialog = true;
                  }
                })
              }
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            if (this.cleanupFooterText(this.mustStorage()).length > 0) {
              Text(this.cleanupFooterText(this.mustStorage()))
                .fontSize(12)
                .fontColor(
                  this.mustStorage().cleanup?.phase === 'failed'
                    ? this.palette.indicatorOrange
                    : this.palette.inkSecondary
                )
                .fontFeature('"tnum" 1')
                .padding({ left: 4, right: 4 })
                .width('100%')
            }
          }
          .width('100%')

          // Auto-Release Toggle
          Column({ space: 8 }) {
            Row() {
              Text(L('Release Idle Worktrees Automatically'))
                .fontSize(15)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
                .layoutWeight(1)

              Toggle({ type: ToggleType.Switch, isOn: this.mustStorage().autoRelease })
                .selectedColor(this.palette.brandAccent)
                .onChange((isOn: boolean) => {
                  if (this.storage === null || isOn === this.storage.autoRelease) return;
                  const eng = AppStore.instance.getEngine();
                  if (eng !== null) {
                    eng
                      .setAutoReleaseWorktrees(this.machineId, isOn)
                      .then(() => {
                        this.fetchStorage(true);
                      })
                      .catch((e: Error) => {
                        AppStore.instance.showProblem(e.message);
                      });
                  }
                })
            }
            .width('100%')
            .constraintSize({ minHeight: 50 })
            .padding({ left: 16, right: 16, top: 10, bottom: 10 })
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              L(
                'Automatically clean up worktrees idle for 7 days with no local changes. Conversations and Git branches stay, and restore on the next message.'
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }

        // Worktrees Section Header, Filter & List
        Column({ space: 10 }) {
          if (this.allWorkspaces().length > 0) {
            Row() {
              Text(L('Task Worktrees (%lld)', this.allWorkspaces().length))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .fontFeature('"tnum" 1')
                .layoutWeight(1)

              Text(this.selectMode ? L('Done') : L('Select'))
                .fontSize(13)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.brandAccent)
                .onClick(() => {
                  triggerLightHaptic();
                  this.selectMode = !this.selectMode;
                  this.selectedIds = [];
                })
            }
            .width('100%')
            .padding({ left: 4, right: 4 })

            // All | Clean | Review Segmented Filter
            Row({ space: 4 }) {
              this.renderFilterTab('all', L('All'))
              this.renderFilterTab('clean', L('Clean'))
              this.renderFilterTab('review', L('Review'))
            }
            .width('100%')
            .padding(3)
            .backgroundColor(this.palette.surfaceElevated)
            .borderRadius(10)

            // Per-project Filter Chips when multiple projects exist
            if (this.scopedProjectId.length === 0 && this.distinctProjects().length > 1) {
              Scroll() {
                Row({ space: 6 }) {
                  this.renderProjectChip('all', L('All Projects'))
                  ForEach(
                    this.distinctProjects(),
                    (pid: string) => {
                      this.renderProjectChip(pid, pid)
                    },
                    (pid: string) => `sp-${pid}-${this.projectFilter}`
                  )
                }
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
            }
          }

          Column() {
            if (this.filteredWorkspaces().length === 0) {
              Text(
                this.allWorkspaces().length === 0
                  ? this.scopedProjectId.length > 0
                    ? L('All released.')
                    : L('No task worktrees take up space here.')
                  : L('No worktrees match this filter.')
              )
                .fontSize(14)
                .fontColor(this.palette.inkSecondary)
                .padding(16)
                .width('100%')
            } else {
              ForEach(
                this.filteredWorkspaces(),
                (w: MachineWorkspaceItemDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 16 })
                    }
                    Row({ space: 10 }) {
                      if (this.selectMode) {
                        if (this.selectedIds.includes(w.sessionId)) {
                          Stack({ alignContent: Alignment.Center }) {
                            HermeshSymbol({
                              name: 'checkmark.circle.fill',
                              sizeVp: 21,
                              color: this.palette.brandAccent,
                            })
                          }
                          .width(22)
                          .height(22)
                          .opacity(w.blockReason === 'busy' ? 0.3 : 1)
                        } else {
                          Row()
                            .width(21)
                            .height(21)
                            .borderRadius(10.5)
                            .border({ width: 1.5, color: this.palette.inkTertiary })
                            .opacity(w.blockReason === 'busy' ? 0.3 : 1)
                        }
                      }

                      Column({ space: 3 }) {
                        Text(w.title.length > 0 ? w.title : w.sessionId)
                          .fontSize(15)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(
                            w.blockReason === 'busy' ? this.palette.inkSecondary : this.palette.ink
                          )
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })

                        Row({ space: 6 }) {
                          if (w.projectId.length > 0 && this.scopedProjectId.length === 0) {
                            Text(w.projectId)
                              .fontFamily('monospace')
                              .fontSize(10.5)
                              .fontColor(this.palette.inkSecondary)
                              .backgroundColor(this.palette.surfaceElevated)
                              .borderRadius(4)
                              .padding({ left: 5, right: 5, top: 1, bottom: 1 })
                          }
                          Text(this.worktreeSubtitle(w))
                            .fontSize(12)
                            .fontColor(
                              w.blockReason.length > 0 && w.blockReason !== 'busy'
                                ? '#FF9500'
                                : this.palette.inkSecondary
                            )
                            .fontFeature('"tnum" 1')
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Text(w.sizeError.length === 0 ? formatBytesText(w.sizeBytes) : '—')
                        .fontSize(13.5)
                        .fontColor(this.palette.inkSecondary)
                        .fontFeature('"tnum" 1')

                      if (!this.selectMode) {
                        HermeshSymbol({
                          name: 'chevron.right',
                          sizeVp: 13,
                          color: this.palette.inkTertiary,
                        })
                      }
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 54 })
                    .padding({ left: 16, right: 16, top: 11, bottom: 11 })
                    .onClick(() => {
                      if (this.selectMode) {
                        if (w.blockReason !== 'busy') {
                          triggerLightHaptic();
                          this.toggleSelected(w.sessionId);
                        }
                      } else {
                        triggerLightHaptic();
                        this.detailWorkspace = w;
                      }
                    })
                    .bindContextMenu(
                      this.renderWorktreeRowContextMenu(w.sessionId),
                      ResponseType.LongPress
                    )
                  }
                },
                (w: MachineWorkspaceItemDto) =>
                  `wt-${w.sessionId}-${w.sizeBytes}-${w.blockReason}-${this.selectMode}-${this.selectedIds.includes(w.sessionId)}-${this.palette.isDark}`
              )
            }
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(L('Tap any worktree for details or swipe left to release it.'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 32 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderFilterTab(modeKey: string, label: string) {
    Text(label)
      .fontSize(12.5)
      .fontWeight(this.filterMode === modeKey ? FontWeight.Bold : FontWeight.Medium)
      .fontColor(this.filterMode === modeKey ? this.palette.ink : this.palette.inkSecondary)
      .backgroundColor(this.filterMode === modeKey ? this.palette.surface : Color.Transparent)
      .borderRadius(8)
      .border({
        width: this.filterMode === modeKey ? 0.5 : 0,
        color: this.palette.borderSubtle,
      })
      .padding({ top: 7, bottom: 7 })
      .textAlign(TextAlign.Center)
      .layoutWeight(1)
      .onClick(() => {
        triggerLightHaptic();
        this.filterMode = modeKey;
      })
  }

  @Builder
  renderProjectChip(projectKey: string, label: string) {
    Text(label)
      .fontSize(12)
      .fontWeight(FontWeight.Medium)
      .fontColor(this.projectFilter === projectKey ? '#FFFFFF' : this.palette.ink)
      .backgroundColor(
        this.projectFilter === projectKey ? this.palette.brandAccent : this.palette.surface
      )
      .borderRadius(14)
      .border({
        width: this.projectFilter === projectKey ? 0 : 0.5,
        color: this.palette.borderSubtle,
      })
      .padding({ left: 12, right: 12, top: 6, bottom: 6 })
      .onClick(() => {
        triggerLightHaptic();
        this.projectFilter = projectKey;
      })
  }

  @Builder
  renderBatchFooter() {
    Row({ space: 10 }) {
      Text(
        this.selectedItems().length === 0
          ? L('Select worktrees to release')
          : L(
              '%lld selected · %@',
              this.selectedItems().length,
              formatBytesText(this.sumBytes(this.selectedItems()))
            )
      )
        .fontSize(13.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(this.palette.ink)
        .fontFeature('"tnum" 1')
        .layoutWeight(1)

      Button(L('Release Selected'))
        .height(36)
        .padding({ left: 15, right: 15 })
        .fontSize(13)
        .fontWeight(FontWeight.Medium)
        .backgroundColor(this.palette.danger)
        .fontColor('#FFFFFF')
        .borderRadius(18)
        .enabled(
          this.selectedItems().length > 0 &&
            !(this.storage !== null && isStorageCleanupRunning(this.storage.cleanup))
        )
        .onClick(() => {
          const picked: Array<MachineWorkspaceItemDto> = this.selectedItems();
          let hasRisky: boolean = false;
          for (let i = 0; i < picked.length; i++) {
            if (picked[i].blockReason.length > 0) hasRisky = true;
          }
          if (hasRisky) {
            this.showBatchForceDialog = true;
          } else {
            this.commitBatchRelease();
          }
        })
    }
    .width('100%')
    .padding({ left: 16, right: 16, top: 10, bottom: 12 })
    .backgroundColor(this.palette.surface)
    .border({ width: { top: 0.5 }, color: this.palette.borderSubtle })
  }

  @Builder
  renderCleanIdleModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showCleanIdleDialog = false;
        })

      Column({ space: 12 }) {
        Text(L('Clean Up Idle Worktrees'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(this.cleanIdleModalBody())
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .fontFeature('"tnum" 1')
          .textAlign(TextAlign.Center)
          .width('100%')

        if (this.cleanWorkspaces().length > 0) {
          Button(
            L('Release Unmodified (%@)', formatBytesText(this.sumBytes(this.cleanWorkspaces())))
          )
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              this.showCleanIdleDialog = false;
              this.releaseTargets(this.cleanWorkspaces(), false, false);
            })
        }

        if (this.idleReviewWorkspaces().length > 0) {
          Button(
            L('Force Release All Idle (%@)', formatBytesText(this.sumBytes(this.idleWorkspaces())))
          )
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              this.showCleanIdleDialog = false;
              this.releaseTargets(this.idleWorkspaces(), true, false);
            })
        }

        Button(L('Cancel'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .onClick(() => {
            this.showCleanIdleDialog = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderCleanCacheModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showCleanCacheDialog = false;
        })

      Column({ space: 12 }) {
        Text(L('Clean Cache & Logs'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'Frees %@ of rotated logs, orphan attachment caches, migration backups, and free SQLite pages. All conversations, images, and Git branches stay intact.',
            formatBytesText(this.mustStorage().dataReclaimableBytes)
          )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .fontFeature('"tnum" 1')
          .textAlign(TextAlign.Center)
          .width('100%')

        Button(
          L('Clean in Background (%@)', formatBytesText(this.mustStorage().dataReclaimableBytes))
        )
          .width('100%')
          .height(44)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.brandAccent)
          .fontColor('#FFFFFF')
          .borderRadius(14)
          .onClick(() => {
            this.showCleanCacheDialog = false;
            this.releaseTargets([], false, true);
          })

        Button(L('Cancel'))
          .width('100%')
          .height(42)
          .fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(14)
          .onClick(() => {
            this.showCleanCacheDialog = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderWorktreeDetailModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.detailWorkspace = null;
        })

      Column({ space: 12 }) {
        Row({ space: 8 }) {
          Text(
            this.detailWorkspace!.title.length > 0
              ? this.detailWorkspace!.title
              : this.detailWorkspace!.sessionId
          )
            .fontSize(17)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)

          Stack({ alignContent: Alignment.Center }) {
            HermeshSymbol({
              name: 'xmark',
              sizeVp: 14,
              color: this.palette.inkSecondary,
            })
          }
          .width(32)
          .height(32)
          .borderRadius(16)
          .backgroundColor(this.palette.surfaceElevated)
          .border({ width: 0.5, color: this.palette.borderSubtle })
          .accessibilityDescription(L('Close'))
          .onClick(() => {
            triggerLightHaptic();
            this.detailWorkspace = null;
          })
        }
        .width('100%')

        Column() {
          if (this.detailWorkspace!.projectId.length > 0) {
            Row() {
              Text(L('Project'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
              Text(this.detailWorkspace!.projectId)
                .fontSize(13.5)
                .fontWeight(FontWeight.Medium)
                .fontColor(this.palette.ink)
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 10, bottom: 10 })
            .onClick(() => {
              const target: MachineWorkspaceItemDto | null = this.detailWorkspace;
              if (target !== null && this.scopedProjectId.length === 0) {
                this.detailWorkspace = null;
                const r: AppRouteEntry = createRouteEntry(
                  'StorageProject',
                  target.projectId,
                  this.machineId
                );
                r.projectId = target.projectId;
                AppStore.instance.pushRoute(r);
              }
            })

            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 14 })
          }

          if (this.detailWorkspace!.branch.length > 0) {
            Row() {
              Text(L('Branch'))
                .fontSize(13.5)
                .fontColor(this.palette.inkSecondary)
                .layoutWeight(1)
              Text(this.detailWorkspace!.branch)
                .fontFamily('monospace')
                .fontSize(12.5)
                .fontColor(this.palette.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .width('100%')
            .padding({ left: 14, right: 14, top: 10, bottom: 10 })

            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 14 })
          }

          Row() {
            Text(L('Size'))
              .fontSize(13.5)
              .fontColor(this.palette.inkSecondary)
              .layoutWeight(1)
            Text(
              this.detailWorkspace!.sizeError.length === 0
                ? formatBytesText(this.detailWorkspace!.sizeBytes)
                : '—'
            )
              .fontSize(13.5)
              .fontColor(this.palette.ink)
              .fontFeature('"tnum" 1')
          }
          .width('100%')
          .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        }
        .width('100%')
        .backgroundColor(this.palette.surfaceElevated)
        .borderRadius(14)
        .clip(true)

        if (this.detailWorkspace!.path.length > 0) {
          Column({ space: 4 }) {
            Text(L('Path'))
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
            Text(this.detailWorkspace!.path)
              .fontFamily('monospace')
              .fontSize(11.5)
              .fontColor(this.palette.inkSecondary)
              .width('100%')
              .padding(10)
              .backgroundColor(this.palette.surfaceCode)
              .borderRadius(10)
              .border({ width: 0.5, color: this.palette.borderSubtle })
          }
          .width('100%')
        }

        Column({ space: 4 }) {
          Text(L('Status'))
            .fontSize(12)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .width('100%')
          Text(this.worktreeDetailExplanation(this.detailWorkspace!))
            .fontSize(12.5)
            .fontColor(
              this.detailWorkspace!.blockReason.length === 0 ||
                this.detailWorkspace!.blockReason === 'busy'
                ? this.palette.inkSecondary
                : '#FF9500'
            )
            .width('100%')
        }
        .width('100%')

        if (this.hasSessionInWorld(this.detailWorkspace!.sessionId)) {
          Row({ space: 8 }) {
            HermeshSymbol({
              name: 'bubble.left',
              sizeVp: 16,
              color: '#FFFFFF',
            })
            Text(L('Open Session'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor('#FFFFFF')
          }
          .width('100%')
          .height(44)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.brandAccent)
          .borderRadius(14)
          .onClick(() => {
            const sid: string = this.detailWorkspace?.sessionId ?? '';
            this.detailWorkspace = null;
            if (sid.length > 0) {
              triggerLightHaptic();
              AppStore.instance.openSessionById(sid, this.machineId, false);
            }
          })
        }

        if (this.detailWorkspace!.blockReason !== 'busy') {
          Button(
            this.detailWorkspace!.blockReason.length === 0
              ? L('Release Worktree (%@)', formatBytesText(this.detailWorkspace!.sizeBytes))
              : this.detailWorkspace!.blockReason === 'unverified'
                ? L(
                    'Delete Unverified Directory (%@)',
                    formatBytesText(this.detailWorkspace!.sizeBytes)
                  )
                : L('Force Release Worktree (%@)', formatBytesText(this.detailWorkspace!.sizeBytes))
          )
            .width('100%')
            .height(44)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.danger)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .onClick(() => {
              const target: MachineWorkspaceItemDto | null = this.detailWorkspace;
              this.detailWorkspace = null;
              if (target !== null) {
                if (target.blockReason.length === 0) {
                  this.releaseTargets([target], false, false);
                } else {
                  this.forceConfirmWorkspace = target;
                }
              }
            })
        }
      }
      .width('88%')
      .constraintSize({ maxWidth: 400 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderForceConfirmModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.forceConfirmWorkspace = null;
        })

      Column({ space: 12 }) {
        Text(
          this.forceConfirmWorkspace!.blockReason === 'unverified'
            ? L(
                'Delete unverified folder “%@”?',
                this.forceConfirmWorkspace!.title.length > 0
                  ? this.forceConfirmWorkspace!.title
                  : this.forceConfirmWorkspace!.sessionId
              )
            : L(
                'Force release “%@”?',
                this.forceConfirmWorkspace!.title.length > 0
                  ? this.forceConfirmWorkspace!.title
                  : this.forceConfirmWorkspace!.sessionId
              )
        )
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.forceConfirmWorkspace!.blockReason === 'unverified'
            ? L(
                'This folder inside the managed worktrees directory cannot be matched to a Git worktree and will be permanently deleted.'
              )
            : L(
                'Uncommitted changes or local ignored files inside this worktree can’t be recovered. Conversation and Git branch stay.'
              )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .width('100%')

        Button(
          this.forceConfirmWorkspace!.blockReason === 'unverified'
            ? L('Delete Directory (%@)', formatBytesText(this.forceConfirmWorkspace!.sizeBytes))
            : L('Force Release (%@)', formatBytesText(this.forceConfirmWorkspace!.sizeBytes))
        )
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            const target: MachineWorkspaceItemDto | null = this.forceConfirmWorkspace;
            this.forceConfirmWorkspace = null;
            if (target !== null) {
              this.releaseTargets(
                [target],
                true,
                false,
                false,
                target.blockReason === 'unverified'
              );
            }
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.forceConfirmWorkspace = null;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderBatchForceModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showBatchForceDialog = false;
        })

      Column({ space: 12 }) {
        Text(L('Release %lld selected worktrees?', this.selectedItems().length))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'Selected worktrees include uncommitted changes, local files, or unverified folders that cannot be recovered. Conversations and Git branches stay.'
          )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .width('100%')

        Button(L('Release (%@)', formatBytesText(this.sumBytes(this.selectedItems()))))
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            this.commitBatchRelease();
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showBatchForceDialog = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 12. Grants List (`Grants`) ---

@Component
struct GrantsListRouteView {
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State showConfirmMcpOff: boolean = false;
  @State mcpSwitchEpoch: number = 0;
  @State inheritedSeen: boolean = AppStore.instance.getBoolPref('mcpInheritedSeen', false);

  private findGrantById(grantId: string): ClientGrantDto | null {
    for (let i = 0; i < this.world.clients.length; i++) {
      if (this.world.clients[i].grantId === grantId) {
        return this.world.clients[i];
      }
    }
    return null;
  }

  private cliGrants(): Array<ClientGrantDto> {
    const out: Array<ClientGrantDto> = [];
    for (let i = 0; i < this.world.clients.length; i++) {
      const c: ClientGrantDto = this.world.clients[i];
      if (!c.revoked && c.custodian.length === 0) out.push(c);
    }
    return out;
  }

  private mcpGrants(): Array<ClientGrantDto> {
    const out: Array<ClientGrantDto> = [];
    for (let i = 0; i < this.world.clients.length; i++) {
      const c: ClientGrantDto = this.world.clients[i];
      if (!c.revoked && c.custodian.length > 0) out.push(c);
    }
    return out;
  }

  private mcpServerName(): string {
    const status = this.world.status;
    const raw: string = status.hosted
      ? status.consoleUrl.length > 0
        ? status.consoleUrl
        : 'https://hermesh.io'
      : status.relayUrl;
    return extractHostLabel(raw);
  }

  private grantDisplayName(label: string): string {
    const cleaned: string = cleanClientDisplayLabel(label);
    return cleaned.length > 0 ? cleaned : label;
  }

  private grantIconSpec(grantId: string): string {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return '';
    return eng.getGrantDetail(grantId)?.icon ?? '';
  }

  private mcpGrantNamesList(): string {
    const held: Array<ClientGrantDto> = this.mcpGrants();
    const names: Array<string> = [];
    for (let i = 0; i < held.length; i++) {
      names.push(this.grantDisplayName(held[i].label));
    }
    return names.join(', ');
  }

  private grantUsedSubtitle(c: ClientGrantDto): string {
    if (c.herMachineId.length > 0) {
      return L('All computers · Doesn’t expire');
    }
    let lastSec: number = c.lastSeenSec;
    for (let i = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (s.createdBy === c.clientId && s.updatedAtSec > lastSec) {
        lastSec = s.updatedAtSec;
      }
    }
    const usedPart: string =
      lastSec > 0 ? L('Used %@', formatDateTime(lastSec)) : L('Not used yet');
    const expPart: string =
      c.daysLeft <= 7
        ? L('ends in %lld days', c.daysLeft)
        : L('%lld days left', c.daysLeft);
    return `${usedPart} · ${expPart}`;
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title: L('Grants'),
          trailingText: '+',
          palette: this.palette,
          onTrailingClick: () => {
            AppStore.instance.openSheet(createSheetEntry('ConnectAgent'));
          },
        })

        Scroll() {
          Column({ space: 18 }) {
            // CLI Connections Section
            Column({ space: 8 }) {
              Text(L('CLI Connections'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
                .width('100%')

              Column() {
                if (this.cliGrants().length === 0) {
                  Row({ space: 10 }) {
                    if (!this.world.loaded) {
                      MovingMarkView({
                        sizeVp: 22,
                        motion: 'pulse',
                        isDark: this.palette.isDark,
                      })
                    }
                    Text(this.world.loaded ? L('No grants yet.') : L('Reading your grants…'))
                      .fontSize(14)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .padding(16)
                  .width('100%')
                } else {
                  ForEach(
                    this.cliGrants(),
                    (c: ClientGrantDto, idx: number) => {
                      Column() {
                        if (idx > 0) {
                          Row()
                            .width('100%')
                            .height(0.5)
                            .backgroundColor(this.palette.separator)
                            .margin({ left: 64 })
                        }
                        this.renderGrantRow(c.grantId)
                      }
                    },
                    (c: ClientGrantDto) =>
                      `cli-g-${c.grantId}-${c.label}-${c.online}-${c.daysLeft}-${c.lastSeenSec}-${this.palette.isDark}`
                  )
                }
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .clip(true)
              .border({ width: 0.5, color: this.palette.borderSubtle })

              Text(
                L(
                  'End-to-end encrypted · zero trust. Only the agent holds its key: the server can’t act as it, even if it is compromised. Always available.'
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
                .width('100%')
            }
            .width('100%')

            // MCP Connections Section
            Column({ space: 8 }) {
              Text(L('MCP Connections'))
                .fontSize(12.5)
                .fontWeight(FontWeight.Bold)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
                .width('100%')

              if (this.world.status.mcpInherited && !this.inheritedSeen) {
                Row({ space: 10 }) {
                  Text(
                    L(
                      'These connections were approved before this setting, so MCP stays on. Turn it off here if you no longer need it.'
                    )
                  )
                    .fontSize(12.5)
                    .fontColor(this.palette.ink)
                    .layoutWeight(1)

                  Button(L('OK'))
                    .height(30)
                    .padding({ left: 13, right: 13 })
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .backgroundColor(this.palette.brandAccent)
                    .fontColor('#FFFFFF')
                    .borderRadius(15)
                    .onClick(() => {
                      triggerLightHaptic();
                      this.inheritedSeen = true;
                      AppStore.instance.setBoolPref('mcpInheritedSeen', true);
                    })
                }
                .width('100%')
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })
                .backgroundColor(this.palette.warningSoft)
                .borderRadius(18)
                .border({ width: 0.5, color: this.palette.indicatorOrange })
              }

              Column() {
                Row({ space: 12 }) {
                  Column({ space: 3 }) {
                    Text(L('Allow MCP Connections'))
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.palette.ink)
                    Text(
                      this.world.status.mcpAllowed
                        ? L('%@ can act as these connections within what you approve.', this.mcpServerName())
                        : L('Chat apps such as ChatGPT and Claude connect only this way. Off by default.')
                    )
                      .fontSize(12)
                      .fontColor(this.palette.inkSecondary)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  ForEach(
                    [`mcp-sw-${this.world.status.mcpAllowed}-${this.mcpSwitchEpoch}`],
                    (_key: string) => {
                      Toggle({
                        type: ToggleType.Switch,
                        isOn: this.world.status.mcpAllowed,
                      })
                        .selectedColor(this.palette.brandAccent)
                        .onChange((isOn: boolean) => {
                          if (isOn === this.world.status.mcpAllowed) return;
                          this.mcpSwitchEpoch += 1;
                          if (isOn) {
                            AppStore.instance.openSheet(createSheetEntry('McpOn'));
                          } else {
                            this.showConfirmMcpOff = true;
                          }
                        })
                    },
                    (key: string) => key
                  )
                }
                .width('100%')
                .constraintSize({ minHeight: 56 })
                .padding({ left: 16, right: 16, top: 12, bottom: 12 })

                ForEach(
                  this.mcpGrants(),
                  (c: ClientGrantDto) => {
                    Column() {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 64 })
                      this.renderGrantRow(c.grantId)
                    }
                  },
                  (c: ClientGrantDto) =>
                    `mcp-g-${c.grantId}-${c.label}-${c.online}-${c.daysLeft}-${c.lastSeenSec}-${this.palette.isDark}`
                )
              }
              .width('100%')
              .backgroundColor(this.palette.surface)
              .borderRadius(18)
              .clip(true)
              .border({ width: 0.5, color: this.palette.borderSubtle })

              Text(
                L(
                  'Keys held by %@. If it is compromised, an attacker can act as these connections. Turning this off disconnects them at once: nothing reaches your computers by MCP.',
                  this.mcpServerName()
                )
              )
                .fontSize(12)
                .fontColor(this.palette.inkSecondary)
                .padding({ left: 4, right: 4 })
                .width('100%')
            }
            .width('100%')

            Text(
              L(
                'A grant decides which of your projects, machines and coding agents an agent can use, and for how long.'
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkTertiary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 14, bottom: 32 })
        }
        .align(Alignment.Top)
        .width('100%')
        .layoutWeight(1)
      }
      .width('100%')
      .height('100%')

      if (this.showConfirmMcpOff) {
        this.renderMcpOffConfirmModal()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderGrantRow(grantId: string) {
    if (this.findGrantById(grantId) !== null) {
      Row({ space: 12 }) {
        Stack({ alignContent: Alignment.BottomEnd }) {
          AgentLogoView({
            agentId: resolveGrantAgentId(
              this.findGrantById(grantId)!.label,
              this.grantIconSpec(grantId),
              this.findGrantById(grantId)!.herMachineId,
              this.findGrantById(grantId)!.custodian
            ),
            sizeVp: 36,
            isDark: this.palette.isDark,
          })

          if (this.findGrantById(grantId)!.online) {
            Row()
              .width(10)
              .height(10)
              .borderRadius(5)
              .backgroundColor(this.palette.success)
              .border({ width: 1.5, color: this.palette.surface })
          }
        }
        .width(36)
        .height(36)

        Column({ space: 2 }) {
          Row({ space: 5 }) {
            Text(this.grantDisplayName(this.findGrantById(grantId)!.label))
              .fontSize(15.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.palette.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (isVerifiedDomainGrant(this.findGrantById(grantId)!.label)) {
              TrustedShieldGlyphView({
                sizeVp: 17,
                color: this.palette.success,
              })
            }
          }

          Text(this.grantUsedSubtitle(this.findGrantById(grantId)!))
            .fontSize(12.5)
            .fontColor(
              this.findGrantById(grantId)!.herMachineId.length === 0 &&
                this.findGrantById(grantId)!.daysLeft <= 7
                ? this.palette.indicatorOrange
                : this.palette.inkSecondary
            )
            .fontFeature('"tnum" 1')
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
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
      .constraintSize({ minHeight: 54 })
      .padding({ left: 16, right: 16, top: 11, bottom: 11 })
      .onClick(() => {
        triggerLightHaptic();
        AppStore.instance.pushRoute(createRouteEntry('Grant', grantId));
      })
    }
  }

  @Builder
  renderMcpOffConfirmModal() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showConfirmMcpOff = false;
        })

      Column({ space: 12 }) {
        Text(L('Turn Off MCP Connections?'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          this.mcpGrants().length === 0
            ? L(
                'Nothing will reach your computers by MCP any more, and no new MCP request will appear. CLI connections are not affected.'
              )
            : L(
                'Nothing will reach your computers by MCP any more. %@ will be disconnected at once, and running sessions will stop. CLI connections are not affected. If you turn this on again, each MCP connection must be approved again.',
                this.mcpGrantNamesList()
              )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(
          this.mcpGrants().length === 0 ? L('Turn Off') : L('Turn Off and Disconnect')
        )
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            this.showConfirmMcpOff = false;
            const eng = AppStore.instance.getEngine();
            if (eng !== null) {
              AppStore.instance.expectInAppSigning();
              eng.setMcpAllowed(false).catch((e: Error) => {
                AppStore.instance.showProblem(e.message);
              });
            }
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showConfirmMcpOff = false;
          })
      }
      .width('88%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- 13. Single Grant Detail (`Grant`) ---

@Component
struct GrantDetailRouteView {
  @Prop grantId: string = '';
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  @State wakes: Array<WakeItemDto> = [];
  @State showRenameModal: boolean = false;
  @State draftLabel: string = '';
  @State showDisconnectModal: boolean = false;

  private unsubStore: (() => void) | null = null;
  private wasSheetOpen: boolean = false;

  aboutToAppear(): void {
    this.loadWakes();
    this.wasSheetOpen = AppStore.instance.activeSheet !== null;
    this.unsubStore = AppStore.instance.subscribe(() => {
      const nowOpen: boolean = AppStore.instance.activeSheet !== null;
      if (this.wasSheetOpen && !nowOpen) {
        this.loadWakes();
      }
      this.wasSheetOpen = nowOpen;
    });
  }

  aboutToDisappear(): void {
    if (this.unsubStore !== null) {
      this.unsubStore();
      this.unsubStore = null;
    }
  }

  private getDetail(): GrantDetailDto | null {
    const eng = AppStore.instance.getEngine();
    if (eng === null) return null;
    return eng.getGrantDetail(this.grantId);
  }

  private mustDetail(): GrantDetailDto {
    return this.getDetail()!;
  }

  private displayLabel(raw: string): string {
    const cleaned: string = cleanClientDisplayLabel(raw);
    return cleaned.length > 0 ? cleaned : raw;
  }

  private loadWakes(): void {
    const eng = AppStore.instance.getEngine();
    const d: GrantDetailDto | null = this.getDetail();
    if (eng === null || d === null) return;
    eng
      .listClientWakes(d.grant.clientId)
      .then((items: Array<WakeItemDto> | null) => {
        if (items !== null) {
          this.wakes = items;
        }
      })
      .catch(() => {});
  }

  private projectsScopeValue(d: GrantDetailDto): string {
    if (d.scope.allProjects || d.projectIds.length === 0 || d.projectIds.includes('*')) {
      return L('All projects (including ones added later)');
    }
    return d.projectIds.join(', ');
  }

  private machinesScopeValue(d: GrantDetailDto): string {
    if (d.machineIds.length === 0 || d.machineIds.includes('*')) {
      return L('All machines (including ones that join later)');
    }
    const names: Array<string> = [];
    for (let i = 0; i < d.machineIds.length; i++) {
      const mid: string = d.machineIds[i];
      let found: string = mid;
      for (let j = 0; j < this.world.machines.length; j++) {
        if (this.world.machines[j].machineId === mid) {
          found = this.world.machines[j].name;
          break;
        }
      }
      names.push(found);
    }
    return names.join(', ');
  }

  private agentsScopeValue(d: GrantDetailDto): string {
    if (d.scope.allAgents || d.agents.length === 0 || d.agents.includes('*')) {
      return L('All coding agents');
    }
    const names: Array<string> = [];
    for (let i = 0; i < d.agents.length; i++) {
      names.push(codingAgentTitle(d.agents[i]));
    }
    return names.join(', ');
  }

  private sessionsSummary(clientId: string): string {
    const nowDay: string = new Date().toDateString();
    let total: number = 0;
    let today: number = 0;
    for (let i = 0; i < this.world.sessions.length; i++) {
      const s: SessionCardDto = this.world.sessions[i];
      if (s.createdBy === clientId) {
        total += 1;
        if (s.updatedAtSec > 0 && new Date(s.updatedAtSec * 1000).toDateString() === nowDay) {
          today += 1;
        }
      }
    }
    return L('%lld today · %lld in all', today, total);
  }

  private wakeSubtitle(w: WakeItemDto): string {
    if (w.state !== 'on') {
      return w.reason.length > 0 ? w.reason : L('Not working');
    }
    if (w.lastRingAtSec <= 0) return L('Not woken yet');
    const woken: string = L('Woken %@', formatDateTime(w.lastRingAtSec));
    return w.waiting === 0 ? L('%@ · all read', woken) : L('%@ · %lld waiting', woken, w.waiting);
  }

  private openWakeSheet(c: ClientGrantDto, w: WakeItemDto): void {
    const s: AppSheetEntry = createSheetEntry('Wake', c.clientId);
    s.extra = w.name;
    s.secondExtra = this.displayLabel(c.label);
    AppStore.instance.openSheet(s);
  }

  build() {
    Stack() {
      Column() {
        EnvRouteHeaderBar({
          title:
            this.getDetail() !== null
              ? this.displayLabel(this.getDetail()!.grant.label)
              : L('Grants'),
          forceBack: true,
          palette: this.palette,
        })

        if (this.getDetail() === null) {
          Column({ space: 12 }) {
            HermeshSymbol({
              name: 'checkmark.shield',
              sizeVp: 36,
              color: this.palette.inkTertiary,
            })
            Text(L('This grant is gone'))
              .fontSize(14.5)
              .fontColor(this.palette.inkSecondary)
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else {
          this.renderGrantDetailBody()
        }
      }
      .width('100%')
      .height('100%')

      if (this.showRenameModal && this.getDetail() !== null) {
        this.renderRenameDialog()
      }

      if (this.showDisconnectModal && this.getDetail() !== null) {
        this.renderDisconnectDialog()
      }
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderGrantDetailBody() {
    Scroll() {
      Column({ space: 16 }) {
        // Hero
        Column({ space: 8 }) {
          AgentLogoView({
            agentId: resolveGrantAgentId(
              this.mustDetail().grant.label,
              this.mustDetail().icon,
              this.mustDetail().grant.herMachineId,
              this.mustDetail().grant.custodian
            ),
            sizeVp: 58,
            isDark: this.palette.isDark,
            elevatedShadow: true,
          })

          Row({ space: 6 }) {
            Text(this.displayLabel(this.mustDetail().grant.label))
              .fontSize(21)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.ink)
            if (isVerifiedDomainGrant(this.mustDetail().grant.label)) {
              TrustedShieldGlyphView({
                sizeVp: 18,
                color: this.palette.success,
              })
            }
          }

          Text(L('Rename…'))
            .fontSize(13.5)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.palette.brandAccent)
            .onClick(() => {
              const d: GrantDetailDto | null = this.getDetail();
              if (d !== null) {
                triggerLightHaptic();
                this.draftLabel = this.displayLabel(d.grant.label);
                this.showRenameModal = true;
              }
            })

          Text(
            this.mustDetail().grant.herMachineId.length > 0
              ? L('All computers · Doesn’t expire')
              : L(
                  'Valid until %@ · %lld days left',
                  this.mustDetail().grant.expiresAtText,
                  this.mustDetail().grant.daysLeft
                )
          )
            .fontSize(12.5)
            .fontColor(
              this.mustDetail().grant.herMachineId.length === 0 &&
                this.mustDetail().grant.daysLeft <= 7
                ? this.palette.indicatorOrange
                : this.palette.inkSecondary
            )
            .fontFeature('"tnum" 1')
        }
        .width('100%')
        .padding({ top: 4, bottom: 2 })
        .alignItems(HorizontalAlign.Center)

        // Scope Card: What it can use
        Column({ space: 8 }) {
          Text(L('What it can use'))
            .fontSize(12.5)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')

          Column() {
            this.renderFactRow(kitL('Projects'), this.projectsScopeValue(this.mustDetail()), false)
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })
            this.renderFactRow(kitL('Machines'), this.machinesScopeValue(this.mustDetail()), false)
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })
            this.renderFactRow(L('Coding agents'), this.agentsScopeValue(this.mustDetail()), false)
          }
          .width('100%')
          .backgroundColor(this.palette.surface)
          .borderRadius(18)
          .clip(true)
          .border({ width: 0.5, color: this.palette.borderSubtle })

          Text(L('In these projects it can do anything you can.'))
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        // Connection, Sessions, Last Online & Fingerprint Card
        Column() {
          if (this.mustDetail().grant.custodian.length > 0) {
            this.renderFactRow(
              L('Connects'),
              L(
                'Through %@, which keeps its key',
                extractHostLabel(this.mustDetail().grant.custodian)
              ),
              false
            )
            Row()
              .width('100%')
              .height(0.5)
              .backgroundColor(this.palette.separator)
              .margin({ left: 16 })
          }

          this.renderFactRow(
            L('Sessions'),
            this.sessionsSummary(this.mustDetail().grant.clientId),
            false
          )
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 16 })

          this.renderFactRow(
            L('Last online'),
            this.mustDetail().grant.online
              ? L('Now')
              : this.mustDetail().grant.lastSeenSec > 0
                ? formatDateTime(this.mustDetail().grant.lastSeenSec)
                : '—',
            false
          )
          Row()
            .width('100%')
            .height(0.5)
            .backgroundColor(this.palette.separator)
            .margin({ left: 16 })

          Row({ space: 8 }) {
            Text(L('Fingerprint'))
              .fontSize(15)
              .fontColor(this.palette.ink)
            Blank()
            Text(this.mustDetail().grant.fingerprint)
              .fontFamily('monospace')
              .fontSize(12.5)
              .fontColor(this.palette.inkSecondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            HermeshSymbol({
              name: 'doc.on.doc',
              sizeVp: 13,
              color: this.palette.inkTertiary,
            })
          }
          .width('100%')
          .constraintSize({ minHeight: 50 })
          .padding({ left: 16, right: 16, top: 12, bottom: 12 })
          .onClick(() => {
            const fp: string = this.getDetail()?.grant.fingerprint ?? '';
            if (fp.length > 0) {
              triggerLightHaptic();
              copyTextToClipboard(fp);
              AppStore.instance.showToast(L('Copied'));
            }
          })
        }
        .width('100%')
        .backgroundColor(this.palette.surface)
        .borderRadius(18)
        .clip(true)
        .border({ width: 0.5, color: this.palette.borderSubtle })

        // Scope / Renew / Disconnect Actions
        Column({ space: 10 }) {
          if (this.mustDetail().grant.herMachineId.length === 0) {
            Button(L('Renew…'))
              .width('100%')
              .height(46)
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.brandAccent)
              .fontColor('#FFFFFF')
              .borderRadius(14)
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openSheet(createSheetEntry('Renew', this.grantId));
              })

            Button(L('Change What It Can Use…'))
              .width('100%')
              .height(46)
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .backgroundColor(this.palette.surface)
              .fontColor(this.palette.ink)
              .borderRadius(14)
              .border({ width: 0.5, color: this.palette.borderSubtle })
              .onClick(() => {
                triggerLightHaptic();
                AppStore.instance.openSheet(createSheetEntry('Scope', this.grantId));
              })
          }

          Button(L('Disconnect…'))
            .width('100%')
            .height(46)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.dangerSoft)
            .fontColor(this.palette.danger)
            .borderRadius(14)
            .onClick(() => {
              triggerLightHaptic();
              this.showDisconnectModal = true;
            })

          Text(
            L(
              'Disconnecting revokes access immediately and stops any running sessions. Past session history is kept.'
            )
          )
            .fontSize(12)
            .fontColor(this.palette.inkSecondary)
            .padding({ left: 4, right: 4 })
            .width('100%')
        }
        .width('100%')

        // Wake on New Messages Section (ONLY shown when wakes exist, matching GrantsView.swift:193)
        if (this.wakes.length > 0) {
          Column({ space: 8 }) {
            Text(L('Wake on New Messages'))
              .fontSize(12.5)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')

            Column() {
              ForEach(
                this.wakes,
                (w: WakeItemDto, idx: number) => {
                  Column() {
                    if (idx > 0) {
                      Row()
                        .width('100%')
                        .height(0.5)
                        .backgroundColor(this.palette.separator)
                        .margin({ left: 46 })
                    }
                    Row({ space: 12 }) {
                      HermeshSymbol({
                        name: w.state === 'on' ? 'bell' : 'bell.slash',
                        sizeVp: 18,
                        color: w.state === 'on' ? this.palette.brandAccent : this.palette.inkTertiary,
                      })

                      Column({ space: 2 }) {
                        Text(
                          L(
                            'Wake %@',
                            w.name.length > 0
                              ? w.name
                              : this.displayLabel(this.mustDetail().grant.label)
                          )
                        )
                          .fontSize(15)
                          .fontWeight(FontWeight.Medium)
                          .fontColor(this.palette.ink)
                        Text(this.wakeSubtitle(w))
                          .fontSize(12)
                          .fontColor(this.palette.inkSecondary)
                          .fontFeature('"tnum" 1')
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      Text(w.state === 'on' ? L('Turned On') : L('Not working'))
                        .fontSize(13)
                        .fontColor(w.state === 'on' ? this.palette.success : this.palette.danger)

                      HermeshSymbol({
                        name: 'chevron.right',
                        sizeVp: 14,
                        color: this.palette.inkTertiary,
                      })
                    }
                    .width('100%')
                    .constraintSize({ minHeight: 54 })
                    .padding({ left: 16, right: 16, top: 11, bottom: 11 })
                    .onClick(() => {
                      const d: GrantDetailDto | null = this.getDetail();
                      if (d !== null) {
                        triggerLightHaptic();
                        this.openWakeSheet(d.grant, w);
                      }
                    })
                  }
                },
                (w: WakeItemDto) =>
                  `wk-${w.name}-${w.state}-${w.lastRingAtSec}-${w.waiting}-${this.palette.isDark}`
              )
            }
            .width('100%')
            .backgroundColor(this.palette.surface)
            .borderRadius(18)
            .clip(true)
            .border({ width: 0.5, color: this.palette.borderSubtle })

            Text(
              L(
                'Hermesh calls its routine to wake it when a session it started finishes or another agent writes to it. For another bot on this connection, ask that bot.'
              )
            )
              .fontSize(12)
              .fontColor(this.palette.inkSecondary)
              .padding({ left: 4, right: 4 })
              .width('100%')
          }
          .width('100%')
        }
      }
      .width('100%')
      .padding({ left: 16, right: 16, top: 14, bottom: 32 })
    }
    .align(Alignment.Top)
    .width('100%')
    .layoutWeight(1)
  }

  @Builder
  renderFactRow(label: string, value: string, mono: boolean) {
    Row({ space: 10 }) {
      Text(label)
        .fontSize(15)
        .fontColor(this.palette.ink)
      Blank()
      if (mono) {
        Text(value)
          .fontFamily('monospace')
          .fontSize(13.5)
          .fontColor(this.palette.inkSecondary)
          .fontFeature('"tnum" 1')
          .textAlign(TextAlign.End)
          .layoutWeight(1)
      } else {
        Text(value)
          .fontSize(14)
          .fontColor(this.palette.inkSecondary)
          .fontFeature('"tnum" 1')
          .textAlign(TextAlign.End)
          .layoutWeight(1)
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 50 })
    .padding({ left: 16, right: 16, top: 12, bottom: 12 })
  }

  @Builder
  renderRenameDialog() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showRenameModal = false;
        })

      Column({ space: 12 }) {
        Text(L('Rename This Agent'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'The name you know it by, here and on your other devices; other agents see it too. Naming it after a known app (Grok Bot, Claude) shows that app’s icon.'
          )
        )
          .fontSize(12.5)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)
          .width('100%')

        TextInput({ text: this.draftLabel, placeholder: L('Name') })
          .height(44)
          .fontSize(15)
          .fontColor(this.palette.ink)
          .backgroundColor(this.palette.bg)
          .borderRadius(12)
          .onChange((v: string) => {
            this.draftLabel = v;
          })

        Row({ space: 10 }) {
          Button(L('Cancel'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.surfaceElevated)
            .fontColor(this.palette.ink)
            .borderRadius(14)
            .onClick(() => {
              this.showRenameModal = false;
            })
          Button(L('Rename'))
            .layoutWeight(1)
            .height(42)
            .fontWeight(FontWeight.Medium)
            .backgroundColor(this.palette.brandAccent)
            .fontColor('#FFFFFF')
            .borderRadius(14)
            .enabled(this.draftLabel.trim().length > 0)
            .onClick(() => {
              const nextName: string = this.draftLabel.trim();
              const d: GrantDetailDto | null = this.getDetail();
              this.showRenameModal = false;
              const eng = AppStore.instance.getEngine();
              if (
                eng !== null &&
                d !== null &&
                nextName.length > 0 &&
                nextName !== d.grant.label &&
                nextName !== this.displayLabel(d.grant.label)
              ) {
                AppStore.instance.expectInAppSigning();
                eng.renameGrantLabel(d.grant.grantId, nextName).catch((e: Error) => {
                  AppStore.instance.showProblem(e.message);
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
      .borderRadius(20)
      .border({ width: 0.5, color: this.palette.borderSubtle })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderDisconnectDialog() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          this.showDisconnectModal = false;
        })

      Column({ space: 12 }) {
        Text(L('Disconnect “%@”?', this.displayLabel(this.mustDetail().grant.label)))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.palette.ink)
          .textAlign(TextAlign.Center)

        Text(
          L(
            'Access will be revoked immediately and running sessions will stop. Past session history is kept. You will need to pair again to reconnect.'
          )
        )
          .fontSize(13)
          .fontColor(this.palette.inkSecondary)
          .textAlign(TextAlign.Center)

        Button(L('Disconnect'))
          .width('100%')
          .height(42)
          .backgroundColor(this.palette.danger)
          .fontColor('#FFFFFF')
          .borderRadius(10)
          .onClick(() => {
            const gid: string = this.getDetail()?.grant.grantId ?? '';
            this.showDisconnectModal = false;
            const eng = AppStore.instance.getEngine();
            if (eng !== null && gid.length > 0) {
              eng
                .revokeGrant(gid)
                .then(() => {
                  AppStore.instance.popRoute();
                })
                .catch((e: Error) => {
                  AppStore.instance.showProblem(e.message);
                });
            }
          })

        Button(L('Cancel'))
          .width('100%')
          .height(40)
          .backgroundColor(this.palette.surfaceElevated)
          .fontColor(this.palette.ink)
          .borderRadius(10)
          .onClick(() => {
            this.showDisconnectModal = false;
          })
      }
      .width('86%')
      .constraintSize({ maxWidth: 380 })
      .padding(20)
      .backgroundColor(this.palette.surface)
      .borderRadius(18)
      .border({ width: 0.5, color: this.palette.border })
    }
    .width('100%')
    .height('100%')
  }
}

// --- Public Exported Route Dispatcher (`EnvironmentsGrantsRouteView`) ---

@Component
export struct EnvironmentsGrantsRouteView {
  @Prop routeKind: string = '';
  @Prop route: AppRouteEntry = createRouteEntry('Machines');
  @Prop world: WorldSnapshotDto = createEmptyWorldSnapshot();
  @Prop isDemo: boolean = false;
  @Prop darkMode: boolean = false;
  @Prop palette: HermeshPalette = LIGHT_PALETTE;

  build() {
    Column() {
      if (isAccountSettingsRoute(this.routeKind)) {
        AccountSettingsRouteView({
          routeKind: this.routeKind,
          route: this.route,
          world: this.world,
          isDemo: this.isDemo,
          darkMode: this.darkMode,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Machines' || this.routeKind === 'Environments') {
        MachinesListView({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Machine') {
        MachineDetailRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'EnvironmentName') {
        EnvironmentNameRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'EnvironmentHer') {
        EnvironmentHerRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'RemoteDesktop') {
        RemoteDesktopRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Providers') {
        ProvidersRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'MachineAgent') {
        MachineAgentRouteView({
          machineId: resolveRouteMachineId(this.route),
          providerId: resolveRouteProviderId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'ProviderHistory') {
        ProviderHistoryRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Network') {
        NetworkRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Projects') {
        ProjectsRouteView({
          machineId: resolveRouteMachineId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Project') {
        ProjectDetailRouteView({
          machineId: resolveRouteMachineId(this.route),
          projectId: resolveRouteProjectId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Storage') {
        StorageRouteView({
          machineId: resolveRouteMachineId(this.route),
          scopedProjectId: '',
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'StorageProject') {
        StorageRouteView({
          machineId: resolveRouteMachineId(this.route),
          scopedProjectId: resolveRouteProjectId(this.route),
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Grants') {
        GrantsListRouteView({
          world: this.world,
          palette: this.palette,
        })
      } else if (this.routeKind === 'Grant') {
        GrantDetailRouteView({
          grantId: this.route.id,
          world: this.world,
          palette: this.palette,
        })
      } else {
        MachinesListView({
          world: this.world,
          palette: this.palette,
        })
      }
    }
    .width('100%')
    .height('100%')
  }
}
