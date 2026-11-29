import { shell } from "electron";
import { execFile } from "node:child_process";
import os from "node:os";
import path from "node:path";
import type { StarCheck, StarResult } from "../shared/bridge";
import { classifyGhStarCheck } from "../shared/star";

const REPOSITORY = "hermeshai/hermesh";
export const GITHUB_REPO_URL = `https://github.com/${REPOSITORY}`;

let loginPath: string | null = null;
let resolvingPath: Promise<string> | null = null;

function extraBinDirs(): string[] {
  const home = os.homedir();
  if (process.platform === "win32") {
    const prog = process.env.ProgramFiles || "C:\\Program Files";
    const local = process.env.LOCALAPPDATA || path.join(home, "AppData", "Local");
    return [path.join(prog, "GitHub CLI"), path.join(local, "Programs", "GitHub CLI")];
  }
  return [
    "/opt/homebrew/bin",
    "/usr/local/bin",
    path.join(home, ".local", "bin"),
    "/run/current-system/sw/bin",
    "/nix/var/nix/profiles/default/bin",
  ];
}

function resolveLoginPath(): Promise<string> {
  if (loginPath !== null) return Promise.resolve(loginPath);
  if (process.platform === "win32" || process.env.HERMESH_STAR_PROMPT === "1") {
    loginPath = "";
    return Promise.resolve("");
  }
  if (!resolvingPath) {
    const sh = process.env.SHELL || (process.platform === "darwin" ? "/bin/zsh" : "/bin/sh");
    resolvingPath = new Promise<string>((resolve) => {
      execFile(sh, ["-lic", 'printf "%s" "$PATH"'], { timeout: 3_000 }, (_err, stdout) => {
        loginPath = typeof stdout === "string" ? stdout.trim() : "";
        resolve(loginPath);
      });
    });
  }
  return resolvingPath;
}

async function ghEnv(): Promise<NodeJS.ProcessEnv> {
  const shellPath = await resolveLoginPath();
  const cur = process.env.PATH || process.env.Path || "";
  const parts = [...cur.split(path.delimiter), ...shellPath.split(path.delimiter), ...extraBinDirs()].filter(Boolean);
  const merged = [...new Set(parts)].join(path.delimiter);
  return {
    ...process.env,
    PATH: merged,
    GH_PROMPT_DISABLED: "1",
    GH_DEBUG: "",
    NO_COLOR: "1",
  };
}

function runGh(args: string[], env: NodeJS.ProcessEnv): Promise<{ ok: boolean; code?: string | number; output: string }> {
  return new Promise((resolve) => {
    execFile("gh", args, { env, timeout: 8_000 }, (err, stdout, stderr) => {
      if (!err) {
        resolve({ ok: true, output: String(stdout ?? "") });
        return;
      }
      const code = (err as NodeJS.ErrnoException).code;
      resolve({ ok: false, code, output: `${stderr ?? ""}\n${stdout ?? ""}\n${err.message ?? ""}` });
    });
  });
}

/**
 * Checks whether the person's local GitHub CLI has already starred Hermesh, can star it in one click,
 * needs the browser instead, or cannot reach GitHub right now. Disabled in unrelated E2E fixtures.
 */
export async function checkGitHubStar(): Promise<StarCheck> {
  if (process.env.HERMESH_E2E_FIXTURE && process.env.HERMESH_STAR_PROMPT !== "1") return "offline";
  const env = await ghEnv();
  const r = await runGh(["api", "--hostname", "github.com", `user/starred/${REPOSITORY}`, "--silent"], env);
  return classifyGhStarCheck(r);
}

/** Stars Hermesh in place through `gh` when possible; opens the repository in the browser otherwise. */
export async function starGitHubRepo(preferWeb = false): Promise<StarResult> {
  if (!preferWeb) {
    const env = await ghEnv();
    const r = await runGh(["api", "--hostname", "github.com", "-X", "PUT", `user/starred/${REPOSITORY}`, "--silent"], env);
    if (r.ok) return "starred";
  }
  await shell.openExternal(GITHUB_REPO_URL);
  return "opened";
}
