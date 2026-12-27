import { AbilityConstant, ConfigurationConstant, UIAbility, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { window } from '@kit.ArkUI';
import * as lab from 'libharmonylab.so';

const DOMAIN = 0x1234;
const TAG = 'HARMONYLAB';

export function labLog(msg: string): void {
  hilog.info(DOMAIN, TAG, '%{public}s', msg);
}

export default class EntryAbility extends UIAbility {
  private coreStarted: boolean = false;
  private lifecycleMode: string = 'pause';

  onCreate(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    try {
      this.context.getApplicationContext().setColorMode(ConfigurationConstant.ColorMode.COLOR_MODE_NOT_SET);
    } catch (e) {
      labLog('setColorMode err: ' + JSON.stringify(e));
    }
    AppStorage.setOrCreate<string>('labCmd', '');
    AppStorage.setOrCreate<number>('labSeq', 0);
    AppStorage.setOrCreate<string>('dnsHost', 'developer.huawei.com');
    AppStorage.setOrCreate<string>('sslCertFile', '/etc/ssl/certs/cacert.pem');
    AppStorage.setOrCreate<string>('huksTag', '');
    AppStorage.setOrCreate<string>('huksMsgs', '');
    this.dispatchWant(want);
  }

  onNewWant(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    this.dispatchWant(want);
  }

  private dispatchWant(want: Want): void {
    const params = want.parameters;
    if (!params) {
      return;
    }
    const lf = params['lifecycle'] as string | undefined;
    if (lf && lf.length > 0) {
      this.lifecycleMode = lf;
    }
    const host = params['dns_host'] as string | undefined;
    if (host && host.length > 0) {
      AppStorage.setOrCreate<string>('dnsHost', host);
    }
    const cert = params['ssl_cert_file'] as string | undefined;
    if (cert !== undefined && cert.length > 0) {
      AppStorage.setOrCreate<string>('sslCertFile', cert);
    }
    const htag = params['tag'] as string | undefined;
    if (htag !== undefined) {
      AppStorage.setOrCreate<string>('huksTag', htag);
    }
    const hmsgs = params['msgs'] as string | undefined;
    if (hmsgs !== undefined) {
      AppStorage.setOrCreate<string>('huksMsgs', hmsgs);
    }
    const cmd = params['cmd'] as string | undefined;
    if (cmd && cmd.length > 0) {
      if (cmd === 'core' || cmd === 'all_local' || cmd === 'core_only') {
        this.coreStarted = true;
      }
      const seq = (AppStorage.get<number>('labSeq') ?? 0) + 1;
      AppStorage.setOrCreate<string>('labCmd', cmd);
      AppStorage.setOrCreate<number>('labSeq', seq);
      labLog('WANT cmd=' + cmd + ' seq=' + seq);
    }
  }

  onWindowStageCreate(windowStage: window.WindowStage): void {
    windowStage.loadContent('pages/Index', (err) => {
      if (err.code) {
        labLog('loadContent failed: ' + JSON.stringify(err));
        return;
      }
      labLog('READY EntryAbility window loaded');
    });
  }

  onForeground(): void {
    if (this.coreStarted && this.lifecycleMode === 'pause') {
      const ms = lab.coreControl('resume');
      labLog('LIFE onForeground core.resume_ms=' + ms.toFixed(2));
    } else {
      labLog('LIFE onForeground');
    }
  }

  onBackground(): void {
    if (this.coreStarted && this.lifecycleMode === 'pause') {
      const ms = lab.coreControl('pause');
      labLog('LIFE onBackground core.pause_ms=' + ms.toFixed(2));
    } else {
      labLog('LIFE onBackground');
    }
  }
}
