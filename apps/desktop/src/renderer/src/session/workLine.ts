import type { TFunction } from "i18next";
import { SessionStatus, type Session, type SessionProjection } from "@hermesh/proto/session";
import { dateOf, liveReasoningText, parseTransientRetry, sessionFocusText, sessionWaitKind, sessionWork, statusTitle } from "@hermesh/core";

/** What a session's agent does now, for the working line at the end of its conversation (ConnectionLine); undefined when it is not at work. */
export function workLine(projection: SessionProjection | null, session: Session | undefined, t: TFunction<"thread">) {
  if (session?.status === SessionStatus.PREPARING) return { text: t("work.starting") };
  if (session?.status === SessionStatus.QUEUED && !session.offlineQueued && !session.queueHeld) {
    return { text: statusTitle(SessionStatus.QUEUED) };
  }
  if (session?.status !== SessionStatus.RUNNING) return undefined;
  const kind = sessionWork(projection);
  const rawFocus = sessionFocusText(projection);
  const since = dateOf(projection?.runs.find((r) => r.runId === session.activeRunId)?.startedAt);
  const thinking = liveReasoningText(projection);
  if (kind === "waiting") {
    const retry = parseTransientRetry(rawFocus);
    if (retry) {
      const text =
        retry.kind === "network"
          ? retry.attempt ? t("work.retryNetworkAttempt", { attempt: retry.attempt }) : t("work.retryNetwork")
          : retry.kind === "rate_limit"
            ? retry.attempt ? t("work.retryRateLimitAttempt", { attempt: retry.attempt }) : t("work.retryRateLimit")
            : retry.kind === "server"
              ? retry.attempt ? t("work.retryServerAttempt", { attempt: retry.attempt }) : t("work.retryServer")
              : retry.attempt ? t("work.retryGenericAttempt", { attempt: retry.attempt }) : t("work.retryGeneric");
      return { text, since, thinking };
    }
    if (rawFocus) return { text: rawFocus, since, thinking };
    const waitKind = sessionWaitKind(projection);
    const [text, stepKey] =
      waitKind === "generating_content"
        ? [t("work.generating"), "work.generatingStep" as const]
        : waitKind === "analyzing_results"
          ? [t("work.analyzing"), "work.analyzingStep" as const]
          : [t("work.waiting"), "work.waitingStep" as const];
    return {
      text,
      stepKey,
      since,
      quietSince: dateOf(session.progress?.quietSince),
      thinking,
    };
  }
  return {
    text: rawFocus ?? t(`work.${kind}`),
    since,
    thinking,
  };
}
