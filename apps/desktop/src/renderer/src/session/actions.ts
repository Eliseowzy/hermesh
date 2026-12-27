import type { Session } from "@hermesh/proto/session";
import { displayTitle } from "@hermesh/core";
import { i18n } from "../../../shared/i18n";
import { sessions } from "../api";
import type { Store } from "../store";

// What the session page does, also for the app menu (Session → Interrupt This Turn, Answer Question, Copy Session ID).

/** Stops the turn in progress; the session stays and goes on with the next message. */
export function interrupt(st: Store, s: Session) {
  return st.run(() => sessions.interruptSession({ sessionId: s.sessionId }), i18n.t("session:actions.interrupted", { title: displayTitle(s) }));
}

export function copySessionId(st: Store, s: Session) {
  navigator.clipboard.writeText(s.sessionId).then(() => st.show(i18n.t("session:actions.copiedId")));
}

/**
 * Puts the cursor in the pending question's answer field, or on its first option when it takes no words.
 * The question shows with its conversation, which may still be loading when the session is: a second for it.
 */
export function focusAnswer(until = performance.now() + 1000) {
  const pane = document.querySelector(".split.many > .pane.focus") ?? document;
  const at = pane.querySelector<HTMLElement>("#qtext") ?? pane.querySelector<HTMLElement>(".qx .qopt");
  if (at) at.focus();
  else if (performance.now() < until) requestAnimationFrame(() => focusAnswer(until));
}
