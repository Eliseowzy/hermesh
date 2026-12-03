export type TerminalProxyEnv = {
  setEnv: Record<string, string>;
  unsetEnv: string[];
};

const envKeyRe = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function formatPosixProxyLines(proxy?: TerminalProxyEnv): string {
  if (!proxy) return "";
  const lines: string[] = [];
  const unset = proxy.unsetEnv.filter((k) => envKeyRe.test(k));
  if (unset.length > 0) lines.push(`unset ${unset.join(" ")}`);
  for (const [k, v] of Object.entries(proxy.setEnv)) {
    if (!envKeyRe.test(k) || /[\r\n\0]/.test(v)) continue;
    lines.push(`export ${k}='${v.replaceAll("'", "'\\''")}'`);
  }
  return lines.length > 0 ? lines.join("\n") + "\n" : "";
}

export function formatPowerShellProxyPrefix(proxy?: TerminalProxyEnv): string {
  if (!proxy) return "";
  const stmts: string[] = [];
  for (const k of proxy.unsetEnv) {
    if (envKeyRe.test(k)) stmts.push(`Remove-Item Env:\\${k} -ErrorAction SilentlyContinue`);
  }
  for (const [k, v] of Object.entries(proxy.setEnv)) {
    if (!envKeyRe.test(k) || /[\r\n\0]/.test(v)) continue;
    stmts.push(`$env:${k}='${v.replaceAll("'", "''")}'`);
  }
  return stmts.length > 0 ? stmts.join("; ") + "; " : "";
}
