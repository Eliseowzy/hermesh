import { browserOutcome, detailsOf, callTarget, toolObject, hourMinute, isYesterday, modelName, monthDay, sameDay, weekday, withinWeek, workSummary, type ToolView, type WorkItem } from "@hermesh/her-client";
import type { ModelSummary, ModelsListResult, PermissionMode, ThinkingLevel } from "@hermesh/her-protocol";
import { i18n } from "../../../shared/i18n";

// Her's words for times, steps, models and permissions, in the app's language.

// Keys made at run time (`steps.read.done`): the typed lookup cannot check them.
const t = i18n.getFixedT(null, "her") as unknown as (key: string, o?: Record<string, unknown>) => string;
const locale = () => i18n.language;

/** When something last changed: "15:42" today, "Yesterday", a weekday within the week, else the date. */
export function shortTime(d: Date, now: Date): string {
  if (sameDay(d, now)) return hourMinute(d);
  if (isYesterday(d, now)) return t("time.yesterday");
  if (withinWeek(d, now)) return weekday(d, locale());
  return monthDay(d, locale());
}

/** A time line before a message, only for the first one and after a pause: "Today 18:22". */
export function timeLine(at: Date, previous: Date | undefined, now: Date, pause: number): string | null {
  if (previous && at.getTime() - previous.getTime() < pause) return null;
  const day = sameDay(at, now) ? t("time.today") : isYesterday(at, now) ? t("time.yesterday") : withinWeek(at, now) ? weekday(at, locale()) : monthDay(at, locale());
  return `${day} ${hourMinute(at)}`;
}

/** A moment near now or not: "今晚 23:00", "明天 00:00", "昨天 09:00", "11 月 10 日 09:00". */
export function momentText(d: Date, now: Date): string {
  const time = hourMinute(d);
  if (sameDay(d, now)) return `${t(d.getHours() >= 18 ? "time.tonight" : "time.today")} ${time}`;
  if (isYesterday(now, d)) return `${t("time.tomorrow")} ${time}`;
  if (isYesterday(d, now)) return `${t("time.yesterday")} ${time}`;
  return `${monthDay(d, locale())} ${time}`;
}

/** A message's time beside it: when it was sent, "15:42" today, else with its day. */
export function messageTime(d: Date, now: Date): string {
  return sameDay(d, now) ? hourMinute(d) : shortTime(d, now) + " " + hourMinute(d);
}

/** A file's size as people read it. */
export const sizeText = (n: number) => (n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : `${Math.max(1, Math.ceil(n / 1024))} KB`);

/** How long something took or has run, in its two largest units: "48 s", "2 min 14 s", "3 hr 5 min". */
export function durationText(ms: number): string {
  const s = Math.max(1, Math.round(ms / 1000));
  const part = (unit: "seconds" | "minutes" | "hours" | "days", count: number) => t(`time.${unit}`, { count });
  const pair = (big: string, small: string, rest: number) => (rest > 0 ? t("time.pair", { big, small }) : big);
  if (s < 60) return part("seconds", s);
  if (s < 3600) return pair(part("minutes", Math.trunc(s / 60)), part("seconds", s % 60), s % 60);
  if (s < 86400) return pair(part("hours", Math.trunc(s / 3600)), part("minutes", Math.trunc(s / 60) % 60), Math.trunc(s / 60) % 60);
  return pair(part("days", Math.trunc(s / 86400)), part("hours", Math.trunc(s / 3600) % 24), Math.trunc(s / 3600) % 24);
}

/** Keep raw browser arguments and element ids out of the progress summary. */
export function stepObject(tool: ToolView): string {
  const target = callTarget(tool.name, tool.args);
  switch (target.name) {
    case "browser_navigate": {
      try {
        const url = new URL(String(target.args.url));
        if (url.protocol === "https:" || url.protocol === "http:") return url.host;
      } catch { /* history and reload have no URL */ }
      return t("steps.browser.navigation");
    }
    case "browser_snapshot": return t("steps.browser.read");
    case "browser_screenshot": return t("steps.browser.capture");
    case "browser_tabs": return t("steps.browser.tabs");
    case "browser_wait": return t(target.args.user ? "steps.browser.takeover" : "steps.browser.wait");
    case "browser_act":
      switch (target.args.action) {
        case "fill": case "type": return t("steps.browser.fill");
        case "click": case "dblclick": case "double_click": return t("steps.browser.click");
        case "ask_owner": return t("steps.browser.takeover");
        case "upload": return t("steps.browser.upload");
        default: return t("steps.browser.action");
      }
    case "browser_batch": {
      const steps = target.args.steps;
      const label = t("steps.browser.workflow");
      if (!Array.isArray(steps) || !steps.length) return label;
      const progress = tool.progress?.trimEnd().split("\n").at(-1)?.match(/^Step (\d+) of (\d+) \(browser_\w+\)$/);
      if (tool.state === "running" && progress && Number(progress[2]) === steps.length && Number(progress[1]) <= steps.length) {
        return label + " " + progress[1] + "/" + steps.length;
      }
      return tool.state === "done" ? label + " " + steps.length + "/" + steps.length : label;
    }
    case "browser_eval": case "browser_js": return t("steps.browser.workflow");
    default: return toolObject(tool);
  }
}

export function toolVerb(tool: ToolView): string {
  if (tool.state === "denied") return t("steps.denied.done");
  if (tool.state === "cancelled") return t("steps.cancelled");
  if (tool.state === "awaiting_approval") return t("steps.awaiting");
  const live = tool.state === "running" || tool.state === "pending" || tool.state === "streaming";
  if (callTarget(tool.name, tool.args).name.startsWith("browser_")) {
    const status = live ? "doing" : browserOutcome(detailsOf(tool.result), tool.state === "failed");
    return t(`steps.browser.${status}`);
  }
  return t(`steps.${tool.category}.${live ? "doing" : "done"}`);
}

/** What a run of steps did, in one line as a session's group of calls says it: "读取了 2 个文件、运行了 3 条命令". */
export function workText(items: WorkItem[]): string {
  return workSummary(items).map(({ kind, count }) => t(`steps.count.${kind}`, { count })).join(t("steps.separator"));
}

/** The verb for asking to do a step: "Run", "Edit". */
export function toolDo(category: ToolView["category"]): string {
  return t(`steps.${category}.do`);
}

export function permissionTitle(m: PermissionMode): string {
  return t(`permission.${m}.title`);
}

export function permissionDesc(m: PermissionMode): string {
  return t(`permission.${m}.desc`);
}

export function thinkingTitle(l: ThinkingLevel): string {
  return t(`thinking.${l}`);
}

/** Whether a model offers a thinking level; "default" (the provider decides) it always does. */
export function offersThinking(m: ModelSummary | undefined, l: ThinkingLevel): boolean {
  return l === "default" || !!m?.thinking_levels.includes(l);
}

/** The thinking level that goes with a model: `current` when the model offers it, else off when offered, else default. */
export function thinkingFor(m: ModelSummary | undefined, current: ThinkingLevel | null): ThinkingLevel {
  if (current && current !== "default" && offersThinking(m, current)) return current;
  return offersThinking(m, "off") ? "off" : "default";
}

/** A model's name as its provider lists it, else its short reference. */
export function modelTitle(ref: string, models: ModelsListResult): string {
  return models.models.find((m) => m.id === ref)?.name ?? modelName(ref);
}

/** A model menu's row; `note` says why the current model is there although the menu would leave it out. */
export type MenuModel = ModelSummary & { note?: "noKey" | "hidden" | "gone" };

/**
 * The models a model menu offers: those the environment can use (its model
 * connections are in its console), and first the current one when it is not.
 */
export function menuModels(models: ModelsListResult, current?: string | null): MenuModel[] {
  const list: MenuModel[] = models.models.filter((m) => m.available && m.shown);
  if (!current || list.some((m) => m.id === current)) return list;
  const found = models.models.find((m) => m.id === current);
  if (found) return [{ ...found, note: found.available ? "hidden" : "noKey" }, ...list];
  const provider = current.split("/")[0];
  const keyed = models.providers.some((p) => p.id === provider && p.credential !== "missing");
  const gone: MenuModel = {
    id: current,
    name: modelName(current),
    provider,
    context_window: 0,
    reasoning: false,
    thinking_levels: [],
    default_thinking: "default",
    images: false,
    available: keyed,
    shown: true,
    known: false,
    note: keyed ? "gone" : "noKey",
  };
  return [gone, ...list];
}

/** What a failed task's error kind means. */
export function failureTitle(kind: string): string {
  return i18n.exists(`her:failure.${kind}`) ? t(`failure.${kind}`) : t("failure.unknown");
}

/** What to do about it. */
export function failureAdvice(kind: string, retryable: boolean): string {
  if (i18n.exists(`her:advice.${kind}`)) return t(`advice.${kind}`);
  return retryable ? t("advice.retryable") : t("advice.unknown");
}

