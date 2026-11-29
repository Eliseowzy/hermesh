import type { StarCheck } from "./bridge.ts";

export interface GhCommandOutcome {
  ok: boolean;
  code?: string | number;
  output: string;
}

/**
 * Classifies the outcome of `gh api --hostname github.com user/starred/hermeshai/hermesh --silent`:
 * - 0 exit (HTTP 204): already starred.
 * - HTTP 404: `gh` is authenticated and reached GitHub, and the repo is not starred yet ("canStar").
 * - Missing `gh` binary or unauthenticated / forbidden token: fall back to opening the repo page ("openWeb").
 * - Network / timeout / 5xx failure: stay quiet while offline ("offline").
 */
export function classifyGhStarCheck(r: GhCommandOutcome): StarCheck {
  if (r.ok) return "starred";
  if (r.code === "ENOENT") return "openWeb";
  if (/HTTP 404\b/i.test(r.output)) return "canStar";
  if (r.code === 4 || /auth login|no oauth token|not logged into|HTTP 401\b|HTTP 403\b|authentication/i.test(r.output)) {
    return "openWeb";
  }
  return "offline";
}
