import type { Machine } from "@hermesh/proto/local";

// Her's environments as the Mac app shows them (docs/her-server.md §9): the
// machines Her is on for, each as its Machine.her last said, and the machines
// the first run offers. Worked out from Watch's machines alone, so it can be
// checked without a window.

type Env = Pick<Machine, "machineId" | "machineName" | "local" | "online" | "her">;

/** The environments: the machines Her is on for, this Mac first, then by name. */
export function environments<M extends Env>(machines: M[]): M[] {
  return machines.filter((m) => m.her?.enabled).sort((a, b) => Number(b.local) - Number(a.local) || a.machineName.localeCompare(b.machineName));
}

/** Reached now: this Mac in process, another machine while it is online. */
export const reachable = (m: Pick<Machine, "local" | "online">) => m.local || m.online;

/**
 * The environment to show: the one remembered while it is one and reached, else the first reached one, else the
 * remembered one (offline, to say so) or the first. A remembered environment that went offline must not hold the
 * page: Her runs elsewhere and the owner cannot get to her there. One the owner picked just now (`explicit`) is
 * shown as picked, offline too: the page says so.
 */
export function pickEnvironment<M extends Env>(envs: M[], remembered: string | undefined, explicit = false): M | undefined {
  const pick = remembered ? envs.find((m) => m.machineId === remembered) : undefined;
  if (pick && (explicit || reachable(pick))) return pick;
  return envs.find(reachable) ?? pick ?? envs[0];
}

/**
 * Whether Her's environment menu (`EnvPlace`) is shown on her page: never on a task conversation;
 * shown when Her runs on two or more machines, or when the current environment is unreachable
 * (offline) so a single offline environment still offers a way out ("Add environment…"). A single
 * reachable machine stays uncluttered.
 */
export function showEnvPlace(
  envs: readonly Pick<Machine, "local" | "online">[],
  current: Pick<Machine, "local" | "online"> | undefined,
  conversation?: string,
): boolean {
  if (conversation || !current || envs.length === 0) return false;
  return envs.length >= 2 || !reachable(current);
}

/** Whether the uncached status view (`EnvStatus`) offers the environment menu as a way out. */
export function showEnvStatusPlace(
  envs: readonly Pick<Machine, "local" | "online">[],
  current: Pick<Machine, "local" | "online" | "lastSeen" | "her">,
  isTask = false,
): boolean {
  return !isTask && envState(current).kind === "offline" && showEnvPlace(envs, current);
}

/** Unread messages and approvals, over an environment's assistants (her counts them). */
export function unreadCount(envs: Pick<Machine, "her">[]): number {
  return envs.reduce((n, m) => n + (m.her?.enabled ? m.her.unread : 0), 0);
}

/** The environment `step` places from `currentId`, in the order the name tag's menu lists them; none past either end. */
export function neighborEnv<M extends Pick<Machine, "machineId">>(envs: M[], currentId: string, step: -1 | 1): M | undefined {
  const i = envs.findIndex((m) => m.machineId === currentId);
  return i < 0 ? undefined : envs[i + step];
}

/** The other environments with something unread, for the line above the composer: the most unread first. */
export function unreadElsewhere<M extends Pick<Machine, "machineId" | "her">>(envs: M[], currentId: string): M[] {
  return envs.filter((m) => m.machineId !== currentId && m.her?.enabled && m.her.unread > 0).sort((a, b) => b.her!.unread - a.her!.unread);
}

/**
 * Her on without her grant (docs/her-mesh.md §3.4): her machine keeps a key for her (its software knows
 * the mesh), and the owner has not let her use the computers yet, or revoked it.
 */
export const lacksGrant = (her: Machine["her"]): boolean => !!her?.enabled && !her.mesh && her.clientPublicKey.length > 0;

/**
 * Her was on once and her data is still on the machine (docs/her-server.md §5.6): as the machine says while
 * it answers, else as last seen. A machine older than HerStatus.data never says so.
 */
export const herDataKept = (m: Pick<Machine, "status" | "her">): boolean => (m.status?.her ?? m.her)?.data ?? false;

/** What an environment's Her is doing, for its page. */
export type EnvState =
  | { kind: "offline"; seen?: Date }
  | { kind: "starting" }
  | { kind: "failed"; error: string }
  /** Running, with no model connection that works: the console is where one is added. */
  | { kind: "noModel" }
  | { kind: "ready" };

export function envState(m: Pick<Machine, "local" | "online" | "lastSeen" | "her">): EnvState {
  if (!reachable(m)) return { kind: "offline", seen: m.lastSeen ? new Date(Number(m.lastSeen.seconds) * 1000 + Math.floor(m.lastSeen.nanos / 1e6)) : undefined };
  const her = m.her;
  if (her?.error) return { kind: "failed", error: her.error };
  if (!her?.running) return { kind: "starting" };
  if (!her.modelReady) return { kind: "noModel" };
  return { kind: "ready" };
}

/**
 * A server added since the first run's New Server was chosen (before: the machines then), once Her can be
 * turned on there: offered first, as the owner added it for Her.
 */
export function newServer<M extends Env & Pick<Machine, "status">>(machines: M[], before: ReadonlySet<string>): M | undefined {
  return herChoices(machines).find((c) => !c.why && !before.has(c.machine.machineId))?.machine;
}

/** A machine the first run (and Add Environment) offers, and why it can't be chosen when it can't. */
export type Choice<M> = { machine: M; why: null | "windows" | "needsUpdate" | "offline" | "unsupported"; detail?: string };

/**
 * Where Her can run (docs/her-server.md §9.2): this Mac, then the other
 * machines of the owner, those online first. A machine whose Hermesh is from
 * before Her (it answers, without Her in its status: "needsUpdate",
 * docs/version-skew.md §6.7), or a PC's from before her ran on Windows
 * ("windows"), shows, not to be chosen until it is updated; a machine offline
 * can't be asked now. Those Her is on for already are environments, not
 * choices. What a machine says of Her is in its status while it answers:
 * Machine.her is kept only once Her was on there.
 */
export function herChoices<M extends Env & Pick<Machine, "status">>(machines: M[]): Choice<M>[] {
  return machines
    .filter((m) => !m.her?.enabled)
    .map((m): Choice<M> => {
      if (m.status && !m.status.her) return { machine: m, why: "needsUpdate" };
      const unsupported = (m.status ? m.status.her?.unsupported : m.her?.unsupported) ?? "";
      if (unsupported === "windows") return { machine: m, why: "windows" };
      if (unsupported !== "") return { machine: m, why: "unsupported", detail: unsupported };
      if (!reachable(m)) return { machine: m, why: "offline" };
      return { machine: m, why: null };
    })
    .sort((a, b) => Number(b.machine.local) - Number(a.machine.local) || Number(a.why !== null) - Number(b.why !== null) || a.machine.machineName.localeCompare(b.machine.machineName));
}
