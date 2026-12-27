// HarmonyOS Stage UIAbility entrypoint for Hermesh (`io.hermesh.harmony`):
//   - Captures EL1 bundle native libs path BEFORE switching context.area to EL2
//   - Bootstraps ArkJS globals, 5-language localization tables, and C++ FreeType Latin Modern Math font
//   - Configures immersive edge-to-edge window, safe-area insets, and 600vp / 722vp foldable/tablet breakpoints
//   - Routes App Linking (`https://hermesh.io/{p,s,j}*`, `hermesh://`), notification tap & quick-reply, and E2E Want parameters

import { AbilityConstant, Configuration, ConfigurationConstant, UIAbility, Want, contextConstant } from '@kit.AbilityKit';
import { display, window } from '@kit.ArkUI';
import { AppStore, LaunchAutomationParams } from '../model/AppModel';
import { bootstrapRuntime } from '../model/Bootstrap';
import { RenderBridgeManager } from '../render/RenderEngines';

export default class EntryAbility extends UIAbility {
  private bundleLibDir: string = '';
  private el2FilesDir: string = '';
  private tempDir: string = '';
  private launchParams: LaunchAutomationParams = {
    autoDemo: false,
    e2eSetupRelay: '',
    e2eSetupClaim: '',
    e2eJoinRelay: '',
    e2eJoinOwner: '',
    e2eApproveMachine: '',
    e2eAllowNoPin: false,
    deepLinkUri: '',
    notifySessionId: '',
    notifyMachineId: '',
    notifyPairingCode: '',
    notifyQuestionId: '',
    notifyItemId: '',
    notifyAnswerOption: '',
  };

  override onCreate(want: Want, _launchParam: AbilityConstant.LaunchParam): void {
    // IMPORTANT: read bundleCodeDir BEFORE changing area to EL2 (EL2 mutates bundleCodeDir prefix).
    this.bundleLibDir = `${this.context.bundleCodeDir}/libs/arm64`;

    this.context.area = contextConstant.AreaMode.EL2;
    this.el2FilesDir = this.context.filesDir;
    this.tempDir = this.context.tempDir;

    bootstrapRuntime(this.context.resourceManager, true);
    RenderBridgeManager.instance.configure(this.context.resourceManager, this.tempDir);

    const sysColor = this.context.config?.colorMode;
    AppStore.instance.setSystemColorMode(sysColor === ConfigurationConstant.ColorMode.COLOR_MODE_DARK);

    this.launchParams = this.extractWantParams(want);
    AppStore.instance.boot(this.context, this.bundleLibDir, this.el2FilesDir, this.launchParams, this.tempDir);
  }

  override onNewWant(want: Want, _launchParam: AbilityConstant.LaunchParam): void {
    const p = this.extractWantParams(want);
    if (p.e2eAllowNoPin) {
      AppStore.instance.e2eAllowNoPin = true;
    }
    if (p.autoDemo) {
      AppStore.instance.enterDemoMode();
    } else if (p.e2eSetupRelay.length > 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        eng.setupNewAccount(p.e2eSetupRelay, p.e2eSetupClaim);
      }
    } else if (p.e2eApproveMachine.length > 0) {
      const eng = AppStore.instance.getEngine();
      if (eng !== null) {
        eng.approvePairing(p.e2eApproveMachine, 'machine', 'Mac Host Live');
      }
    } else if (
      p.notifySessionId.length > 0 ||
      p.notifyPairingCode.length > 0 ||
      p.notifyMachineId.length > 0
    ) {
      AppStore.instance.dispatchLaunchNotificationParams(p);
    } else if (p.deepLinkUri.length > 0) {
      AppStore.instance.handleDeepLinkUri(p.deepLinkUri);
    }
  }

  override onConfigurationUpdate(newConfig: Configuration): void {
    bootstrapRuntime(this.context.resourceManager, false);
    if (newConfig.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK) {
      AppStore.instance.setSystemColorMode(true);
    } else if (newConfig.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_LIGHT) {
      AppStore.instance.setSystemColorMode(false);
    }
    AppStore.instance.notify();
  }

  override onWindowStageCreate(windowStage: window.WindowStage): void {
    windowStage.getMainWindow().then((win: window.Window) => {
      AppStore.instance.attachWindow(win);
      try {
        win.setWindowLayoutFullScreen(true).catch(() => {});
        const updateMetrics = () => {
          try {
            const props = win.getWindowProperties();
            const density = display.getDefaultDisplaySync().densityPixels || 3.0;
            const widthVp = props.windowRect.width / density;
            const sysArea = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_SYSTEM);
            const navArea = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_NAVIGATION_INDICATOR);
            const topVp = Math.max(24, Math.round(sysArea.topRect.height / density));
            const botVp = Math.max(12, Math.round(navArea.bottomRect.height / density));
            AppStore.instance.setLayoutMetrics(widthVp >= 600, topVp, botVp, widthVp);
          } catch {
            AppStore.instance.setLayoutMetrics(false, 36, 20, 390);
          }
        };
        updateMetrics();
        win.on('windowSizeChange', () => {
          updateMetrics();
        });
      } catch {
        // Fallback layout metrics remain active
      }
    }).catch(() => {});

    windowStage.loadContent('pages/Index', (err) => {
      if (err && err.code) {
        AppStore.instance.bootError = err.message ?? 'Failed to load pages/Index';
        AppStore.instance.notify();
      }
    });
  }

  override onForeground(): void {
    AppStore.instance.onForeground();
  }

  override onBackground(): void {
    AppStore.instance.onBackground();
  }

  private extractWantParams(want: Want): LaunchAutomationParams {
    const p = want.parameters;
    const strParam = (key: string): string => {
      if (!p) return '';
      const v = p[key];
      return typeof v === 'string' ? v : '';
    };
    const boolParam = (key: string): boolean => {
      if (!p) return false;
      const v = p[key];
      return v === true || v === 'true' || v === '1' || v === 1;
    };
    return {
      autoDemo: boolParam('demo'),
      e2eSetupRelay: strParam('e2e_setup_relay'),
      e2eSetupClaim: strParam('e2e_setup_claim'),
      e2eJoinRelay: strParam('e2e_join_relay'),
      e2eJoinOwner: strParam('e2e_join_owner'),
      e2eApproveMachine: strParam('e2e_approve_machine'),
      e2eAllowNoPin: boolParam('e2e_allow_no_pin'),
      deepLinkUri: want.uri ?? '',
      notifySessionId: strParam('hermesh_session'),
      notifyMachineId: strParam('hermesh_machine'),
      notifyPairingCode: strParam('hermesh_pairing'),
      notifyQuestionId: strParam('hermesh_question'),
      notifyItemId: strParam('hermesh_item'),
      notifyAnswerOption: strParam('hermesh_answer'),
    };
  }
}
