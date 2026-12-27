import { HvigorNode, HvigorPlugin } from '@ohos/hvigor';
import { appTasks, OhosAppContext, OhosPluginId } from '@ohos/hvigor-ohos-plugin';

/**
 * Derives a monotonically increasing versionCode from a semantic version name,
 * matching Android's `versionCodeOf` in `apps/android/app/build.gradle.kts`:
 *   - `MAJOR.MINOR.PATCH` -> `MAJOR * 1_000_000 + MINOR * 10_000 + PATCH * 100 + 99`
 *   - `MAJOR.MINOR.PATCH-label.N` (N in 1..98) -> `MAJOR * 1_000_000 + MINOR * 10_000 + PATCH * 100 + N`
 *   - `0.0.0-dev` -> `1`
 */
function versionCodeOf(version: string): number {
  if (version === '0.0.0-dev') {
    return 1;
  }
  const m = /^(\d{1,3})\.(\d{1,2})\.(\d{1,2})(?:-[A-Za-z]+\.(\d{1,2}))?$/.exec(version);
  if (!m) {
    throw new Error(`HERMESH_VERSION ${version}: give MAJOR.MINOR.PATCH or MAJOR.MINOR.PATCH-label.N`);
  }
  const major = Number.parseInt(m[1], 10);
  const minor = Number.parseInt(m[2], 10);
  const patch = Number.parseInt(m[3], 10);
  const pre = m[4] ?? '';
  const n = pre.length === 0 ? 99 : Number.parseInt(pre, 10);
  if (pre.length > 0 && (n < 1 || n > 98)) {
    throw new Error(`HERMESH_VERSION ${version}: N runs from 1 to 98`);
  }
  return major * 1_000_000 + minor * 10_000 + patch * 100 + n;
}

function hermeshVersionPlugin(): HvigorPlugin {
  return {
    pluginId: 'hermeshVersionPlugin',
    apply(node: HvigorNode) {
      const raw = (process.env.HERMESH_VERSION ?? '').trim().replace(/^v/, '');
      if (raw.length === 0) {
        return;
      }
      const appCtx = node.getContext(OhosPluginId.OHOS_APP_PLUGIN) as OhosAppContext | undefined;
      if (!appCtx) {
        return;
      }
      const appJsonOpt = appCtx.getAppJsonOpt();
      appJsonOpt.app.versionName = raw;
      appJsonOpt.app.versionCode = versionCodeOf(raw);
      appCtx.setAppJsonOpt(appJsonOpt);
    }
  };
}

export default {
  system: appTasks,
  plugins: [hermeshVersionPlugin()]
};
