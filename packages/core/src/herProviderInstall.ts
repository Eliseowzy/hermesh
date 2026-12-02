import type { Machine } from "@hermesh/proto/local";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { codingAgentTitle } from "./agents";
import { isActive, isFailed, isQueuePaused } from "./sessions";

export type HerProviderInstallKind = "install" | "fix_managed" | "fix_broken";

export type HerProviderInstallPhase = "running" | "attention" | "failed" | "done";

export const HER_PROVIDER_INSTALLS_KEY = "hermesh:her-provider-installs:v1";

type MachineHerInfo = Pick<Machine, "local" | "online" | "her" | "status">;

/**
 * Whether Her on the target environment itself is running with a ready model,
 * so she can execute shell commands directly on that environment to install or repair a provider CLI.
 */
export function canAskHerToInstall(m: MachineHerInfo | undefined): boolean {
  if (!m || !(m.local || m.online)) return false;
  const her = m.status?.her ?? m.her;
  return Boolean(her?.enabled && her.running && her.modelReady && !her.error);
}

/** Basic progress phase of a linked Her install conversation for a settings row. */
export function herProviderInstallPhase(session: Session | undefined): HerProviderInstallPhase | null {
  if (!session || session.status === SessionStatus.ARCHIVED) return null;
  if (session.status === SessionStatus.WAITING_INPUT || isQueuePaused(session)) return "attention";
  if (isFailed(session)) return "failed";
  if (isActive(session)) return "running";
  return "done";
}

export function isHerProviderInstallActive(phase: HerProviderInstallPhase | null): boolean {
  return phase === "running" || phase === "attention";
}

export interface HerProviderInstallPromptOptions {
  kind: HerProviderInstallKind;
  agent: string;
  machineName: string;
  docUrl?: string;
  packageSpec?: string;
  failureDetail?: string;
  loginCmd?: string;
  locale?: string;
}

/** Builds a clear, self-contained prompt for a new Her conversation to install or repair an agent provider CLI. */
export function herProviderInstallPrompt(opts: HerProviderInstallPromptOptions): string {
  const title = codingAgentTitle(opts.agent);
  const zh = (opts.locale ?? "").toLowerCase().startsWith("zh");
  const env = opts.machineName.trim();
  const doc = opts.docUrl?.trim();
  const detail = opts.failureDetail?.trim();
  const pkg = opts.packageSpec?.trim();
  const login = opts.loginCmd?.trim();

  if (zh) {
    const parts: string[] = [];
    if (opts.kind === "fix_managed") {
      parts.push(
        `在当前环境${env ? `（${env}）` : ""}自动安装 ${title}${pkg ? `（npm 包 ${pkg}）` : ""} 时失败${detail ? `：${detail}` : ""}。`,
        `请帮我排查并修复缺少的依赖或环境问题，完成 ${title} 命令行工具的安装。`,
      );
    } else if (opts.kind === "fix_broken") {
      parts.push(
        `当前环境${env ? `（${env}）` : ""}上的 ${title} 命令行工具目前无法正常运行${detail ? `：${detail}` : ""}。`,
        `请帮我排查并配置好 ${title} 的命令行工具${doc ? `（官方文档：${doc}）` : ""}。`,
      );
    } else {
      parts.push(
        `请帮我在当前环境${env ? `（${env}）` : ""}安装 ${title} 命令行工具${doc ? `，参考官方文档：${doc}` : ""}。`,
      );
    }
    parts.push("安装完成后请确认可执行文件在默认 PATH 中可用并检查 --version 输出。");
    if (login) {
      parts.push(`如果还需要账号登录，完成后提醒我运行 \`${login}\`。`);
    }
    return parts.join("");
  }

  const parts: string[] = [];
  if (opts.kind === "fix_managed") {
    parts.push(
      `Automatic installation of ${title}${pkg ? ` (npm package ${pkg})` : ""} failed on this environment${env ? ` (${env})` : ""}${detail ? `: ${detail}` : ""}.`,
      `Please diagnose and fix the missing prerequisites or environment issue, then install the ${title} CLI.`,
    );
  } else if (opts.kind === "fix_broken") {
    parts.push(
      `The ${title} CLI on this environment${env ? ` (${env})` : ""} cannot currently run${detail ? `: ${detail}` : ""}.`,
      `Please diagnose and set up the ${title} CLI${doc ? ` (official docs: ${doc})` : ""}.`,
    );
  } else {
    parts.push(
      `Please install the ${title} CLI on this environment${env ? ` (${env})` : ""}${doc ? ` following the official installation docs: ${doc}` : ""}.`,
    );
  }
  parts.push("After installation, verify the executable is available on the default PATH and check its --version output.");
  if (login) {
    parts.push(`If sign-in is needed afterward, remind me to run \`${login}\`.`);
  }
  return parts.join(" ");
}

export interface KeyValueStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

export function linkedHerInstallKey(machineId: string, agent: string): string {
  return `${machineId}\0${agent}`;
}

export function readLinkedHerInstalls(storage: KeyValueStorage | null | undefined): Record<string, string> {
  if (!storage) return {};
  try {
    const raw = storage.getItem(HER_PROVIDER_INSTALLS_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === "string" && v !== "") out[k] = v;
    }
    return out;
  } catch {
    return {};
  }
}

export function writeLinkedHerInstall(
  storage: KeyValueStorage | null | undefined,
  machineId: string,
  agent: string,
  sessionId: string,
): Record<string, string> {
  const next = { ...readLinkedHerInstalls(storage), [linkedHerInstallKey(machineId, agent)]: sessionId };
  try {
    storage?.setItem(HER_PROVIDER_INSTALLS_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage quota or private mode errors.
  }
  return next;
}

export function removeLinkedHerInstall(
  storage: KeyValueStorage | null | undefined,
  machineId: string,
  agent: string,
): Record<string, string> {
  const next = { ...readLinkedHerInstalls(storage) };
  delete next[linkedHerInstallKey(machineId, agent)];
  try {
    storage?.setItem(HER_PROVIDER_INSTALLS_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage quota or private mode errors.
  }
  return next;
}
