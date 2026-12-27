// Root Stage Page (`pages/Index`) for Hermesh on HarmonyOS NEXT:
//   - Hosts hidden offscreen ArkWeb workers for Shiki 242-language syntax highlighting
//     and Mermaid vector PDF diagram rasterization
//   - Implements 1:1 Android/iOS RootView + MainView + SideMenu/Rail/Sidebar + 53-Route NavStack
//     + AccountSheet + 25-SheetKind SheetHost + Demo Mode bar + hardware back stack handling
//   - Renders global Computer Control screen overlay, HUKS hardware-signing sheet,
//     2-digit MatchCard, problem alert, and 6-second Undo Toast.

import { DARK_PALETTE, HermeshSymbol, MovingMarkView, paletteForMode } from '../design/Theme';
import {
  createEmptyWorldSnapshot,
  HerMainStateDto,
  JoinMatchResult,
  L,
  SigningBatchDto,
  WorldSnapshotDto,
} from '../gen/hermesh_sdk';
import {
  ActiveScreenConfig,
  AppRouteEntry,
  AppSheetEntry,
  AppStore,
  createRouteEntry,
  UndoToastState,
} from '../model/AppModel';
import { RenderBridgeManager } from '../render/RenderEngines';
import {
  EnvironmentsGrantsRouteView,
  ManagementSheetDispatcherView,
} from '../views/EnvironmentsGrantsAccountView';
import { HerPane } from '../views/HerAndOfficeView';
import { HerOfficeSheetView, HerWorkbookSheetView } from '../views/HerOfficeAndWorkbookView';
import { HerRouteDispatcherView } from '../views/HerSubPagesView';
import { OnboardingView, PostSetupGuideView } from '../views/OnboardingView';
import {
  CompactRailView,
  DrawerSidebarView,
  OverviewPane,
  UsageLimitsSheetView,
} from '../views/OverviewAndSessionsView';
import {
  JoinMatchOverlay,
  PairingApprovalSheetView,
  ScreenControlOverlay,
  SigningModalOverlay,
} from '../views/ScreenAndSigningOverlays';
import {
  SessionAttachmentRouteView,
  SessionDetailView,
  SessionFileRouteView,
  SessionFolderRouteView,
} from '../views/SessionDetailView';
import {
  AcceptShareSheetView,
  MigrateSessionSheetView,
  PublishSessionSheetView,
  SessionChangesSheetView,
  SessionInfoSheetView,
  SessionShareSheetView,
} from '../views/SessionMigrationAndShareSheets';
import {
  ImportSessionsSheetView,
  NewSessionView,
  SessionSearchSheetView,
  SessionsHubView,
} from '../views/SessionsHubAndNewView';

function isHerRouteKind(kind: string): boolean {
  return (
    kind === 'HerSettings' ||
    kind === 'HerConnectors' ||
    kind === 'HerConnector' ||
    kind === 'HerConnectorTools' ||
    kind === 'HerConnectorGroup' ||
    kind === 'HerChannels' ||
    kind === 'HerChannelAdd' ||
    kind === 'HerChannelAccount' ||
    kind === 'HerChannelPlace' ||
    kind === 'Progress' ||
    kind === 'ProgressAgent' ||
    kind === 'Routines' ||
    kind === 'Routine' ||
    kind === 'RoutineRun' ||
    kind === 'HerFiles' ||
    kind === 'HerMemory' ||
    kind === 'HerModel' ||
    kind === 'HerModelChoice' ||
    kind === 'HerProvider' ||
    kind === 'HerEnvironment' ||
    kind === 'HerStorage' ||
    kind === 'HerConsole' ||
    kind === 'HerSkills' ||
    kind === 'HerSkill' ||
    kind === 'HerSearch' ||
    kind === 'HerBrowser'
  );
}

function isFullHeightSheet(kind: string): boolean {
  return (
    kind === 'UsageLimits' ||
    kind === 'Search' ||
    kind === 'ImportSessions' ||
    kind === 'SessionChanges' ||
    kind === 'SessionInfo' ||
    kind === 'HerOffice' ||
    kind === 'HerWorkbook' ||
    kind === 'AddProject' ||
    kind === 'AddGroup' ||
    kind === 'Scope' ||
    kind === 'Share' ||
    kind === 'Publish'
  );
}

@Entry
@Component
struct Index {
  @State phase: string = AppStore.instance.phase;
  @State bootError: string = AppStore.instance.bootError;
  @State isDemo: boolean = AppStore.instance.isDemo;
  @State darkMode: boolean = AppStore.instance.darkMode;
  @State wideLayout: boolean = AppStore.instance.wideLayout;
  @State windowWidthVp: number = AppStore.instance.windowWidthVp;
  @State topInsetVp: number = AppStore.instance.topInsetVp;
  @State bottomInsetVp: number = AppStore.instance.bottomInsetVp;

  @State root: string = AppStore.instance.root;
  @State selectedSessionId: string = AppStore.instance.selectedSessionId;
  @State selectedMachineId: string = AppStore.instance.selectedMachineId;
  @State routeStack: Array<AppRouteEntry> = AppStore.instance.routeStack;
  @State activeSheet: AppSheetEntry | null = AppStore.instance.activeSheet;
  @State accountSheetOpen: boolean = AppStore.instance.accountSheetOpen;
  @State accountRouteStack: Array<AppRouteEntry> = AppStore.instance.accountRouteStack;
  @State drawerOpen: boolean = AppStore.instance.drawerOpen;
  @State menuRail: boolean = AppStore.instance.menuRail;
  @State guideState: string = AppStore.instance.guideState;

  @State world: WorldSnapshotDto = AppStore.instance.world ?? createEmptyWorldSnapshot();
  @State herState: HerMainStateDto = AppStore.instance.herState;
  @State backgroundEpoch: number = AppStore.instance.backgroundEpoch;
  @State signingBatch: SigningBatchDto | null = AppStore.instance.signingBatch;
  @State signingBusy: boolean = AppStore.instance.signingBusy;
  @State signingError: string = AppStore.instance.signingError;
  @State joinMatch: JoinMatchResult | null = AppStore.instance.joinMatchOverlay;
  @State activeScreen: ActiveScreenConfig | null = AppStore.instance.activeScreen;
  @State toast: UndoToastState | null = AppStore.instance.toast;
  @State problemAlert: string = AppStore.instance.problemAlert;
  @State drawerDragOffsetVp: number = 0;

  private unsubscribe: (() => void) | null = null;
  private dragStartX: number = 0;
  private dragStartY: number = 0;

  aboutToAppear(): void {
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

  onBackPress(): boolean {
    return AppStore.instance.handleBackPress();
  }

  private syncFromStore(): void {
    const s = AppStore.instance;
    this.phase = s.phase;
    this.bootError = s.bootError;
    this.isDemo = s.isDemo;
    this.darkMode = s.darkMode;
    this.wideLayout = s.wideLayout;
    this.windowWidthVp = s.windowWidthVp;
    this.topInsetVp = s.topInsetVp;
    this.bottomInsetVp = s.bottomInsetVp;
    this.root = s.root;
    this.selectedSessionId = s.selectedSessionId;
    this.selectedMachineId = s.selectedMachineId;
    this.routeStack = s.routeStack;
    this.activeSheet = s.activeSheet;
    this.accountSheetOpen = s.accountSheetOpen;
    this.accountRouteStack = s.accountRouteStack;
    this.drawerOpen = s.drawerOpen;
    this.menuRail = s.menuRail;
    this.guideState = s.guideState;
    this.world = s.world;
    this.herState = s.herState;
    this.backgroundEpoch = s.backgroundEpoch;
    this.signingBatch = s.signingBatch;
    this.signingBusy = s.signingBusy;
    this.signingError = s.signingError;
    this.joinMatch = s.joinMatchOverlay;
    this.activeScreen = s.activeScreen;
    this.toast = s.toast;
    this.problemAlert = s.problemAlert;
  }

  private topMainRoute(): AppRouteEntry | null {
    if (this.routeStack.length === 0) return null;
    return this.routeStack[this.routeStack.length - 1];
  }

  private topAccountRoute(): AppRouteEntry | null {
    if (this.accountRouteStack.length === 0) return null;
    return this.accountRouteStack[this.accountRouteStack.length - 1];
  }

  build() {
    Stack() {
      this.renderShell()
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderShell() {
    Stack() {
      // Hidden offscreen ArkWeb workers for Shiki 242-lang & Mermaid vector PDF rendering
      Stack() {
        Web({ src: 'about:blank', controller: RenderBridgeManager.instance.shikiController })
          .width(10)
          .height(10)
          .opacity(0.01)
          .javaScriptAccess(true)
          .fileAccess(false)
          .onlineImageAccess(false)
          .onControllerAttached(() => {
            const proxy = RenderBridgeManager.instance.getGrammarProxy();
            if (proxy !== null) {
              try {
                RenderBridgeManager.instance.shikiController.registerJavaScriptProxy(
                  proxy,
                  'HermeshGrammars',
                  ['read']
                );
              } catch {
                // Ignore duplicate proxy registration
              }
            }
          })
          .onPageEnd(() => {
            const script = RenderBridgeManager.instance.getShikiScript();
            if (script.length > 0) {
              RenderBridgeManager.instance.shikiController
                .runJavaScript('globalThis.readLanguage = function(n){ return HermeshGrammars.read(n); };\n' + script)
                .then(() => {
                  RenderBridgeManager.instance.markShikiReady();
                })
                .catch(() => {});
            }
          })

        Web({ src: 'https://diagram.invalid/index.html', controller: RenderBridgeManager.instance.mermaidController })
          .width(800)
          .height(600)
          .opacity(0.01)
          .javaScriptAccess(true)
          .fileAccess(false)
          .onlineImageAccess(false)
          .onInterceptRequest((event) => {
            if (!event) {
              return null;
            }
            const reqUrl = event.request.getRequestUrl();
            if (reqUrl.startsWith('https://diagram.invalid/')) {
              const rel = reqUrl.replace('https://diagram.invalid/', '');
              if (rel === 'index.html' || rel === 'mermaid.min.js') {
                const ab = RenderBridgeManager.instance.getRawFileBuffer(`Diagram/${rel}`);
                if (ab !== null) {
                  const resp = new WebResourceResponse();
                  resp.setResponseData(ab);
                  resp.setResponseEncoding('utf-8');
                  resp.setResponseMimeType(rel.endsWith('.js') ? 'text/javascript' : 'text/html');
                  resp.setResponseCode(200);
                  resp.setReasonMessage('OK');
                  return resp;
                }
              }
            }
            const nf = new WebResourceResponse();
            nf.setResponseData('Not Found');
            nf.setResponseEncoding('utf-8');
            nf.setResponseMimeType('text/plain');
            nf.setResponseCode(404);
            nf.setReasonMessage('Not Found');
            return nf;
          })
          .onPageEnd(() => {
            RenderBridgeManager.instance.markMermaidReady();
          })
      }
      .width(1)
      .height(1)
      .clip(true)
      .hitTestBehavior(HitTestMode.None)

      // Foreground Phase Gate (Starting | Failed | Onboarding | PostSetupGuide | Ready MainView)
      if (this.phase === 'Starting') {
        this.renderBootLoading()
      } else if (this.phase === 'Failed') {
        this.renderBootFailure()
      } else if (this.phase === 'Onboarding') {
        Column() {
          OnboardingView({ palette: DARK_PALETTE })
        }
        .width('100%')
        .height('100%')
        .padding({ top: this.topInsetVp, bottom: this.bottomInsetVp })
        .backgroundColor('#09090B')
      } else if (this.guideState === 'on' && !this.isDemo) {
        Column() {
          PostSetupGuideView({
            world: this.world,
            palette: paletteForMode(this.darkMode),
          })
        }
        .width('100%')
        .height('100%')
        .padding({ top: this.topInsetVp, bottom: this.bottomInsetVp })
        .backgroundColor(paletteForMode(this.darkMode).bg)
      } else {
        this.renderReadyMainView()
      }

      // Account Settings Modal Sheet (below SheetHost so sheets opened from Settings sit on top!)
      if (this.accountSheetOpen && this.phase === 'Ready') {
        this.renderAccountSettingsModal()
      }

      // Global SheetHost (all 25 SheetKind modals)
      if (this.activeSheet !== null && this.phase === 'Ready') {
        this.renderSheetHostModal()
      }

      // Full-screen Computer Control overlay
      if (this.activeScreen !== null) {
        ScreenControlOverlay({
          config: this.activeScreen,
          palette: paletteForMode(this.darkMode),
        })
      }

      // 5s Undo / 2.4s Info Toast
      if (this.toast !== null) {
        this.renderToastBar()
      }

      // HUKS Hardware Signing Modal (hidden when silent root creation is running)
      if (this.signingBatch !== null && !(this.signingBusy && this.signingError.length === 0 && AppStore.instance.e2eAllowNoPin)) {
        SigningModalOverlay({
          batch: this.signingBatch,
          busy: this.signingBusy,
          errorText: this.signingError,
          palette: paletteForMode(this.darkMode),
        })
      }

      // 2-digit Pairing JoinMatch Modal
      if (this.joinMatch !== null) {
        JoinMatchOverlay({
          info: this.joinMatch,
          palette: paletteForMode(this.darkMode),
        })
      }

      // Global Problem Alert
      if (this.problemAlert.length > 0) {
        this.renderProblemAlert()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.phase === 'Onboarding' ? '#09090B' : paletteForMode(this.darkMode).bg)
  }

  @Builder
  renderBootLoading() {
    Column({ space: 14 }) {
      if (this.world.loaded) {
        MovingMarkView({
          sizeVp: 64,
          motion: 'pulse',
          isDark: this.darkMode,
        })
      }
    }
    .width('100%')
    .height('100%')
    .justifyContent(FlexAlign.Center)
    .backgroundColor(this.world.loaded ? paletteForMode(this.darkMode).bg : '#09090B')
  }

  @Builder
  renderBootFailure() {
    Column({ space: 14 }) {
      HermeshSymbol({
        name: 'exclamationmark.triangle',
        sizeVp: 46,
        color: paletteForMode(this.darkMode).inkSecondary,
      })
      Text(L('Hermesh couldn’t start'))
        .fontSize(22)
        .fontWeight(FontWeight.Bold)
        .fontColor(paletteForMode(this.darkMode).ink)
        .textAlign(TextAlign.Center)
      Text(this.bootError)
        .fontSize(14.5)
        .lineHeight(21)
        .fontColor(paletteForMode(this.darkMode).inkSecondary)
        .textAlign(TextAlign.Center)
      Button(L('Demo Workspace'))
        .height(44)
        .padding({ left: 22, right: 22 })
        .backgroundColor(paletteForMode(this.darkMode).brandAccent)
        .fontColor('#FFFFFF')
        .fontWeight(FontWeight.Medium)
        .borderRadius(22)
        .margin({ top: 4 })
        .onClick(() => {
          AppStore.instance.enterDemoMode();
        })
    }
    .width('100%')
    .height('100%')
    .padding(28)
    .justifyContent(FlexAlign.Center)
  }

  @Builder
  renderReadyMainView() {
    Column() {
      // Adaptive Shell: Expanded Sidebar (>= 722vp) | Compact Rail (600..721vp) | Slide-Aside Drawer (< 600vp)
      Stack() {
        if (this.wideLayout && this.windowWidthVp >= 722 && !this.menuRail) {
          Row() {
            Column() {
              DrawerSidebarView({
                world: this.world,
                palette: paletteForMode(this.darkMode),
              })
            }
            .width(322)
            .height('100%')
            .border({ width: { right: 0.5 }, color: paletteForMode(this.darkMode).border })

            Column() {
              this.renderMainNavigationContent()
            }
            .layoutWeight(1)
            .height('100%')
          }
          .width('100%')
          .height('100%')
        } else if (this.wideLayout) {
          Stack({ alignContent: Alignment.TopStart }) {
            Row() {
              Column() {
                CompactRailView({
                  world: this.world,
                  palette: paletteForMode(this.darkMode),
                })
              }
              .width(74)
              .height('100%')
              .border({ width: { right: 0.5 }, color: paletteForMode(this.darkMode).border })

              Column() {
                this.renderMainNavigationContent()
              }
              .layoutWeight(1)
              .height('100%')
            }
            .width('100%')
            .height('100%')

            // Peek Drawer over medium foldable/tablet width when toggled from rail
            if (this.drawerOpen) {
              Row() {
                Column() {
                  DrawerSidebarView({
                    world: this.world,
                    palette: paletteForMode(this.darkMode),
                  })
                }
                .width(322)
                .height('100%')
                .backgroundColor(this.darkMode ? '#121212' : '#FFFFFF')
                .border({ width: { right: 0.5 }, color: paletteForMode(this.darkMode).border })

                Column()
                  .layoutWeight(1)
                  .height('100%')
                  .backgroundColor('#38000000')
                  .onClick(() => {
                    AppStore.instance.setDrawerOpen(false);
                  })
              }
              .width('100%')
              .height('100%')
            }
          }
          .width('100%')
          .height('100%')
        } else {
          // Compact Phone (< 600vp): 322vp Slide-Aside Card Drawer with parallax & interactive PanGesture matching iOS MainView.swift
          Stack({ alignContent: Alignment.TopStart }) {
            if (this.drawerOpen || this.drawerDragOffsetVp > 0) {
              Column() {
                DrawerSidebarView({
                  world: this.world,
                  palette: paletteForMode(this.darkMode),
                })
              }
              .width(322)
              .height('100%')
              .backgroundColor(this.darkMode ? '#121212' : '#FFFFFF')
              .opacity(
                0.4 + 0.6 * Math.min(1, Math.max(0, ((this.drawerOpen ? 322 : 0) + this.drawerDragOffsetVp) / 322))
              )
              .translate({
                x: -0.25 * (322 - Math.min(322, Math.max(0, (this.drawerOpen ? 322 : 0) + this.drawerDragOffsetVp))),
              })
            }

            Stack() {
              Column() {
                this.renderMainNavigationContent()
              }
              .width('100%')
              .height('100%')
              .backgroundColor(paletteForMode(this.darkMode).bg)

              if (this.drawerOpen || this.drawerDragOffsetVp > 8) {
                Column()
                  .width('100%')
                  .height('100%')
                  .backgroundColor(this.darkMode ? '#70242429' : '#40000000')
                  .opacity(
                    Math.min(1, Math.max(0, ((this.drawerOpen ? 322 : 0) + this.drawerDragOffsetVp) / 322))
                  )
                  .onClick(() => {
                    this.drawerDragOffsetVp = 0;
                    AppStore.instance.setDrawerOpen(false);
                  })
              }
            }
            .width('100%')
            .height('100%')
            .translate({
              x: Math.min(322, Math.max(0, (this.drawerOpen ? 322 : 0) + this.drawerDragOffsetVp)),
            })
            .borderRadius(this.drawerOpen || this.drawerDragOffsetVp > 8 ? 44 : 0)
            .clip(true)
            .shadow(
              this.drawerOpen || this.drawerDragOffsetVp > 8
                ? { radius: 28, color: '#2A000000', offsetX: -8, offsetY: 0 }
                : { radius: 0, color: '#00000000', offsetX: 0, offsetY: 0 }
            )
            .border(
              this.drawerOpen || this.drawerDragOffsetVp > 8
                ? { width: 0.5, color: paletteForMode(this.darkMode).border }
                : { width: 0 }
            )
            .animation({ duration: this.drawerDragOffsetVp !== 0 ? 0 : 240, curve: Curve.FastOutSlowIn })
            .gesture(
              PanGesture({ fingers: 1, direction: PanDirection.Horizontal, distance: 16 })
                .onActionUpdate((event: GestureEvent) => {
                  if (this.routeStack.length > 0) return;
                  if (!this.drawerOpen && event.offsetX > 0) {
                    this.drawerDragOffsetVp = Math.min(322, event.offsetX);
                  } else if (this.drawerOpen && event.offsetX < 0) {
                    this.drawerDragOffsetVp = Math.max(-322, event.offsetX);
                  }
                })
                .onActionEnd((event: GestureEvent) => {
                  if (this.routeStack.length > 0) {
                    this.drawerDragOffsetVp = 0;
                    return;
                  }
                  const currentX = (this.drawerOpen ? 322 : 0) + this.drawerDragOffsetVp;
                  const vel = event.velocityX;
                  this.drawerDragOffsetVp = 0;
                  if (!this.drawerOpen && (currentX > 110 || vel > 450)) {
                    AppStore.instance.setDrawerOpen(true);
                  } else if (this.drawerOpen && (currentX < 230 || vel < -380)) {
                    AppStore.instance.setDrawerOpen(false);
                  }
                })
                .onActionCancel(() => {
                  this.drawerDragOffsetVp = 0;
                })
            )
          }
          .width('100%')
          .height('100%')
        }
      }
      .width('100%')
      .layoutWeight(1)

      // Persistent Demo Mode Bottom Bar (DemoView.kt parity)
      if (this.isDemo) {
        this.renderDemoBottomBar()
      }
    }
    .width('100%')
    .height('100%')
    .padding({ top: this.topInsetVp, bottom: this.isDemo ? 0 : this.bottomInsetVp })
    .backgroundColor(paletteForMode(this.darkMode).bg)
  }

  @Builder
  renderMainNavigationContent() {
    if (this.routeStack.length > 0) {
      ForEach(
        [this.routeStack[this.routeStack.length - 1]],
        (topRoute: AppRouteEntry) => {
          this.renderPushedRouteEntry(topRoute)
        },
        (r: AppRouteEntry) =>
          `main-rt-${this.routeStack.length}-${r.kind}-${r.id}-${r.sessionId}-${r.machineId}-${r.path}-${r.extra}`
      )
    } else if (this.selectedSessionId.length > 0 && this.root !== 'Her') {
      ForEach(
        [this.selectedSessionId],
        (sid: string) => {
          SessionDetailView({
            machineId: this.selectedMachineId,
            sessionId: sid,
            showBackButton: this.root !== 'Session',
            palette: paletteForMode(this.darkMode),
          })
        },
        (sid: string) => `root-sess-${sid}-${this.selectedMachineId}-${this.darkMode}`
      )
    } else if (this.root === 'Her') {
      HerPane({
        world: this.world,
        herState: this.herState,
        backgroundEpoch: this.backgroundEpoch,
        palette: paletteForMode(this.darkMode),
      })
    } else if (this.root === 'NewSession') {
      NewSessionView({
        world: this.world,
        palette: paletteForMode(this.darkMode),
      })
    } else if (this.root === 'Sessions') {
      SessionsHubView({
        world: this.world,
        isPushed: false,
        palette: paletteForMode(this.darkMode),
      })
    } else if (this.root === 'Machines' || this.root === 'Environments') {
      EnvironmentsGrantsRouteView({
        routeKind: 'Machines',
        route: createRouteEntry('Machines'),
        world: this.world,
        isDemo: this.isDemo,
        darkMode: this.darkMode,
        palette: paletteForMode(this.darkMode),
      })
    } else if (this.root === 'Grants') {
      EnvironmentsGrantsRouteView({
        routeKind: 'Grants',
        route: createRouteEntry('Grants'),
        world: this.world,
        isDemo: this.isDemo,
        darkMode: this.darkMode,
        palette: paletteForMode(this.darkMode),
      })
    } else {
      OverviewPane({
        world: this.world,
        isDemo: this.isDemo,
        palette: paletteForMode(this.darkMode),
      })
    }
  }

  @Builder
  renderPushedRouteEntry(route: AppRouteEntry) {
    if (route.kind === 'Sessions') {
      SessionsHubView({
        world: this.world,
        isPushed: true,
        palette: paletteForMode(this.darkMode),
      })
    } else if (route.kind === 'Session') {
      SessionDetailView({
        machineId: route.machineId,
        sessionId: route.sessionId.length > 0 ? route.sessionId : route.id,
        showBackButton: true,
        palette: paletteForMode(this.darkMode),
      })
    } else if (route.kind === 'SessionFile') {
      SessionFileRouteView({
        route: route,
        palette: paletteForMode(this.darkMode),
      })
    } else if (route.kind === 'SessionFolder') {
      SessionFolderRouteView({
        route: route,
        palette: paletteForMode(this.darkMode),
      })
    } else if (route.kind === 'SessionAttachment') {
      SessionAttachmentRouteView({
        route: route,
        palette: paletteForMode(this.darkMode),
      })
    } else if (isHerRouteKind(route.kind)) {
      HerRouteDispatcherView({
        route: route,
        world: this.world,
        herState: this.herState,
        palette: paletteForMode(this.darkMode),
      })
    } else {
      EnvironmentsGrantsRouteView({
        routeKind: route.kind,
        route: route,
        world: this.world,
        isDemo: this.isDemo,
        darkMode: this.darkMode,
        palette: paletteForMode(this.darkMode),
      })
    }
  }

  @Builder
  renderAccountSettingsModal() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          if (!AppStore.instance.eraseInProgress) {
            AppStore.instance.closeAccountSettings();
          }
        })

      Column() {
        Column() {
          if (this.accountRouteStack.length > 0) {
            ForEach(
              [this.accountRouteStack[this.accountRouteStack.length - 1]],
              (topAccRoute: AppRouteEntry) => {
                this.renderPushedRouteEntry(topAccRoute)
              },
              (r: AppRouteEntry) =>
                `acc-rt-${this.accountRouteStack.length}-${r.kind}-${r.id}-${r.sessionId}-${r.machineId}-${r.path}-${r.extra}`
            )
          } else {
            EnvironmentsGrantsRouteView({
              routeKind: 'AccountSettingsRoot',
              route: createRouteEntry('AccountSettingsRoot'),
              world: this.world,
              isDemo: this.isDemo,
              darkMode: this.darkMode,
              palette: paletteForMode(this.darkMode),
            })
          }
        }
        .width('100%')
        .layoutWeight(1)

        if (this.isDemo) {
          this.renderSheetDemoCaption()
        }
      }
      .width('100%')
      .constraintSize({ maxWidth: 620 })
      .height('92%')
      .backgroundColor(paletteForMode(this.darkMode).bg)
      .borderRadius({ topLeft: 32, topRight: 32 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: paletteForMode(this.darkMode).border })
      .shadow({ radius: 32, color: '#38000000', offsetX: 0, offsetY: -6 })
      .clip(true)
      .padding({ bottom: this.bottomInsetVp })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSheetHostModal() {
    if (this.activeSheet !== null) {
      ForEach(
        [this.activeSheet!],
        (sheet: AppSheetEntry) => {
          this.renderSheetHostEntry(sheet)
        },
        (s: AppSheetEntry) =>
          `sh-${s.kind}-${s.id}-${s.sessionId}-${s.machineId}-${s.turn}-${s.extra}-${s.secondExtra}-${this.darkMode}`
      )
    }
  }

  @Builder
  renderSheetHostEntry(sheet: AppSheetEntry) {
    Stack({ alignContent: Alignment.Bottom }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          AppStore.instance.closeSheet();
        })

      Column() {
        Column() {
          if (sheet.kind === 'UsageLimits') {
            UsageLimitsSheetView({
              world: this.world,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'Search') {
            SessionSearchSheetView({
              world: this.world,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'ImportSessions') {
            ImportSessionsSheetView({
              world: this.world,
              machineId: sheet.machineId,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'Pairing') {
            PairingApprovalSheetView({
              pairingCode: sheet.id,
              world: this.world,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'SessionInfo') {
            SessionInfoSheetView({
              sessionId: sheet.sessionId.length > 0 ? sheet.sessionId : sheet.id,
              machineId: sheet.machineId,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'SessionChanges') {
            SessionChangesSheetView({
              sessionId: sheet.sessionId.length > 0 ? sheet.sessionId : sheet.id,
              machineId: sheet.machineId,
              turnOrdinal: sheet.turn,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'MigrateSession') {
            MigrateSessionSheetView({
              sessionId: sheet.sessionId.length > 0 ? sheet.sessionId : sheet.id,
              targetMachineId: sheet.machineId,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'Share' || sheet.kind === 'ShareWho') {
            SessionShareSheetView({
              sessionId: sheet.sessionId.length > 0 ? sheet.sessionId : sheet.id,
              machineId: sheet.machineId,
              whoOnly: sheet.kind === 'ShareWho',
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'AcceptShare') {
            AcceptShareSheetView({
              inviteLink: sheet.extra.length > 0 ? sheet.extra : sheet.id,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'Publish') {
            PublishSessionSheetView({
              sessionId: sheet.sessionId.length > 0 ? sheet.sessionId : sheet.id,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'HerOffice') {
            HerOfficeSheetView({
              machineId: sheet.machineId,
              sessionId: sheet.sessionId,
              filePath: sheet.extra,
              fileName: sheet.secondExtra,
              palette: paletteForMode(this.darkMode),
            })
          } else if (sheet.kind === 'HerWorkbook') {
            HerWorkbookSheetView({
              machineId: sheet.machineId,
              sessionId: sheet.sessionId,
              filePath: sheet.extra,
              fileName: sheet.secondExtra,
              palette: paletteForMode(this.darkMode),
            })
          } else {
            ManagementSheetDispatcherView({
              sheet: sheet,
              world: this.world,
              palette: paletteForMode(this.darkMode),
            })
          }
        }
        .width('100%')
        .layoutWeight(isFullHeightSheet(sheet.kind) ? 1 : 0)

        if (this.isDemo) {
          this.renderSheetDemoCaption()
        }
      }
      .width('100%')
      .constraintSize({ maxWidth: 640 })
      .height(isFullHeightSheet(sheet.kind) ? '94%' : 'auto')
      .backgroundColor(paletteForMode(this.darkMode).bg)
      .borderRadius({ topLeft: 32, topRight: 32 })
      .border({ width: { top: 0.5, left: 0.5, right: 0.5 }, color: paletteForMode(this.darkMode).border })
      .shadow({ radius: 32, color: '#38000000', offsetX: 0, offsetY: -6 })
      .clip(true)
      .padding({ bottom: this.bottomInsetVp })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  renderSheetDemoCaption() {
    Row() {
      Text(L('Demo Mode · All changes are simulated'))
        .fontSize(12)
        .fontColor(paletteForMode(this.darkMode).inkSecondary)
        .textAlign(TextAlign.Center)
        .width('100%')
    }
    .width('100%')
    .padding({ top: 8, bottom: 8, left: 16, right: 16 })
    .backgroundColor(this.darkMode ? '#151518' : '#F4F4F7')
    .border({ width: { top: 0.5 }, color: paletteForMode(this.darkMode).borderSubtle })
  }

  @Builder
  renderDemoBottomBar() {
    Row({ space: 10 }) {
      Column({ space: 2 }) {
        Text(L('Demo Mode'))
          .fontSize(14.5)
          .fontWeight(FontWeight.Medium)
          .fontColor(paletteForMode(this.darkMode).ink)
        Text(L('Simulated data · No real tasks run'))
          .fontSize(11.5)
          .fontColor(paletteForMode(this.darkMode).inkSecondary)
          .maxLines(1)
      }
      .alignItems(HorizontalAlign.Start)
      .layoutWeight(1)

      Text(L('Exit Demo'))
        .fontSize(14.5)
        .fontWeight(FontWeight.Medium)
        .fontColor(paletteForMode(this.darkMode).accentText)
        .padding({ left: 10, right: 10, top: 8, bottom: 8 })
        .onClick(() => {
          AppStore.instance.exitDemoMode(false);
        })

      Row() {
        Text(L('Connect My Computer'))
          .fontSize(13.5)
          .fontWeight(FontWeight.Medium)
          .fontColor('#FFFFFF')
      }
      .height(34)
      .padding({ left: 14, right: 14 })
      .alignItems(VerticalAlign.Center)
      .backgroundColor(paletteForMode(this.darkMode).brandAccent)
      .borderRadius(17)
      .onClick(() => {
        AppStore.instance.exitDemoMode(true);
      })
    }
    .width('100%')
    .padding({ left: 18, right: 18, top: 10, bottom: Math.max(10, this.bottomInsetVp) })
    .backgroundColor(this.darkMode ? '#17171A' : '#FFFFFF')
    .border({ width: { top: 0.5 }, color: paletteForMode(this.darkMode).border })
  }

  @Builder
  renderToastBar() {
    if (this.toast !== null) {
      Column() {
        Blank()
        Row({ space: 14 }) {
          Text(this.toast!.message)
            .fontSize(14.5)
            .fontColor(paletteForMode(this.darkMode).ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (this.toast!.canUndo) {
            Text(L('Undo'))
              .fontSize(14.5)
              .fontWeight(FontWeight.Medium)
              .fontColor(paletteForMode(this.darkMode).accentText)
              .onClick(() => {
                if (this.toast !== null) {
                  this.toast.onUndo();
                }
                AppStore.instance.dismissToast();
              })
          }
        }
        .constraintSize({ maxWidth: 400 })
        .padding({ left: 18, right: 18, top: 11, bottom: 11 })
        .backgroundColor(this.darkMode ? '#242429' : '#FFFFFF')
        .borderRadius(999)
        .border({ width: 0.5, color: paletteForMode(this.darkMode).border })
        .shadow({ radius: 20, color: '#24000000', offsetX: 0, offsetY: 6 })
        .margin({ left: 24, right: 24, bottom: this.bottomInsetVp + (this.isDemo ? 68 : 20) })
      }
      .width('100%')
      .height('100%')
      .alignItems(HorizontalAlign.Center)
      .hitTestBehavior(HitTestMode.Transparent)
    }
  }

  @Builder
  renderProblemAlert() {
    Stack() {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor('#66000000')
        .onClick(() => {
          AppStore.instance.dismissProblem();
        })

      Column({ space: 14 }) {
        Text(L('Something went wrong'))
          .fontSize(17)
          .fontWeight(FontWeight.Bold)
          .fontColor(paletteForMode(this.darkMode).ink)
          .textAlign(TextAlign.Center)
        Text(this.problemAlert)
          .fontSize(13.5)
          .lineHeight(19)
          .fontColor(paletteForMode(this.darkMode).inkSecondary)
          .textAlign(TextAlign.Center)
        Button(L('OK'))
          .width('100%')
          .height(42)
          .backgroundColor(paletteForMode(this.darkMode).brandAccent)
          .fontColor('#FFFFFF')
          .fontWeight(FontWeight.Medium)
          .borderRadius(21)
          .onClick(() => {
            AppStore.instance.dismissProblem();
          })
      }
      .width('84%')
      .constraintSize({ maxWidth: 300 })
      .padding(20)
      .backgroundColor(paletteForMode(this.darkMode).surface)
      .borderRadius(22)
      .border({ width: 0.5, color: paletteForMode(this.darkMode).border })
      .shadow({ radius: 28, color: '#33000000', offsetX: 0, offsetY: 10 })
    }
    .width('100%')
    .height('100%')
  }
}
