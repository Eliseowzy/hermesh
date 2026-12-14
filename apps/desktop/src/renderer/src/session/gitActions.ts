import type { GitDeliveryKind, PullRequestKind } from "../gitLinks";

// Kept free of runtime proto enum imports so Node's strip-only test runner runs these tests directly.

/** A delivery step the branch popover asks the session's agent to carry out, as an ordinary message. */
export type GitAction =
  | "commitPushPr"
  | "commitPushDraft"
  | "commitPush"
  | "commitOnly"
  | "pushPr"
  | "pushDraft"
  | "push"
  | "createPr"
  | "createDraft";

/** Which choice list a state offers; the remembered default is kept per slot. */
export type GitActionSlot = "dirty" | "dirtyPr" | "unpushed" | "unpushedPr" | "pushed";

export interface GitActionChoices {
  slot: GitActionSlot;
  /** All choices, the one that goes all the way to a pull request first. */
  actions: GitAction[];
}

/**
 * The delivery actions for a branch's state, or none when there is nothing to deliver: a pull request that is open
 * (or a draft) already takes whatever is pushed, so only commit and push are offered then.
 */
export function gitActionChoices(kind: GitDeliveryKind, prKind: PullRequestKind, hasBranch: boolean): GitActionChoices | null {
  if (!hasBranch) return null;
  const hasPr = prKind === "open" || prKind === "draft";
  switch (kind) {
    case "dirty":
      return hasPr
        ? { slot: "dirtyPr", actions: ["commitPush", "commitOnly"] }
        : { slot: "dirty", actions: ["commitPushPr", "commitPushDraft", "commitPush", "commitOnly"] };
    case "unpushed":
      return hasPr ? { slot: "unpushedPr", actions: ["push"] } : { slot: "unpushed", actions: ["pushPr", "pushDraft", "push"] };
    case "pushed":
      return hasPr ? null : { slot: "pushed", actions: ["createPr", "createDraft"] };
    case "clean":
    case "merged":
      return null;
  }
}

export interface ActionStore {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
}

const storeKey = "git-quick-actions";
const defaultStore = (): ActionStore | undefined => (typeof localStorage === "undefined" ? undefined : localStorage);

function readDefaults(store: ActionStore | undefined): Partial<Record<GitActionSlot, GitAction>> {
  try {
    const v = JSON.parse(store?.getItem(storeKey) ?? "{}");
    return v && typeof v === "object" ? v : {};
  } catch {
    return {};
  }
}

/** The primary button's action: the one last picked for this slot, or the first. */
export function primaryGitAction(choices: GitActionChoices, store = defaultStore()): GitAction {
  const picked = readDefaults(store)[choices.slot];
  return picked && choices.actions.includes(picked) ? picked : choices.actions[0]!;
}

/** Remembers a pick from the menu as the slot's primary action. */
export function rememberGitAction(slot: GitActionSlot, action: GitAction, store = defaultStore()) {
  if (!store) return;
  store.setItem(storeKey, JSON.stringify({ ...readDefaults(store), [slot]: action }));
}
