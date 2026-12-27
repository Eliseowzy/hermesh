import type { EmailInvite, GetStatusResponse, SessionPresence, SessionViewer, Share, SharedSession, SharePerson, ShareRequest, Sharing } from "@hermesh/proto/local";

// What the session page, the sidebar and Settings read from the owner's
// sharing state (LocalService.Watch's sharing, docs/collaboration.md §4.6).

/** Whether this account can share at all: its relay lets it (a center of many owners). */
export function canShare(sh: Sharing | undefined): boolean {
  return sh?.available === true;
}

/** Whether menus have “Invite to Collaborate…”: on an own server too, where the panel says what it needs (OfficialOnly.tsx). */
export function offersShare(sh: Sharing | undefined, status: GetStatusResponse | null | undefined): boolean {
  return canShare(sh) || status?.selfHosted === true;
}

/** Whether a machine of this owner's runs a Hermesh too old to be observed: its sessions are shared once it is updated (§4.7). */
export function tooOldToShare(sh: Sharing | undefined, machineId: string): boolean {
  return sh?.outdatedMachineIds.includes(machineId) === true;
}

/** Who this owner shares a session with. */
export function sharesOf(sh: Sharing | undefined, sessionId: string): Share[] {
  return sh?.shares.filter((s) => s.sessionId === sessionId) ?? [];
}

/** How many people this owner shares a session with. */
export function sharedWithCount(sh: Sharing | undefined, sessionId: string): number {
  return new Set(sharesOf(sh, sessionId).map((s) => s.person?.ownerId)).size;
}

/** Requests to observe a session that this device can answer: only the device that made the link knows its session. */
export function requestsOf(sh: Sharing | undefined, sessionId: string): ShareRequest[] {
  return sh?.requests.filter((r) => r.here && r.sessionId === sessionId) ?? [];
}

/** Invites by email this device sent for a session that nobody took yet (§4.10): only it knows their session. */
export function emailInvitesOf(sh: Sharing | undefined, sessionId: string): EmailInvite[] {
  return sh?.emailInvites.filter((e) => e.here && e.sessionId === sessionId) ?? [];
}

/** Whether s is one bare email address, as far as the app checks: the center checks it again. */
export function looksLikeEmail(s: string): boolean {
  return /^[^\s@<>,;"]+@[^\s@<>,;"]+\.[^\s@<>,;"]+$/.test(s.trim());
}

/** The language of an invite email for the app's: the center calls Simplified Chinese "zh". */
export function mailLocale(lang: string): string {
  return lang === "zh-CN" ? "zh" : lang;
}

/** The session another owner shares with this one, if it is one. */
export function sharedSession(sh: Sharing | undefined, sessionId: string | undefined): SharedSession | undefined {
  return sessionId ? sh?.sharedWithMe.find((s) => s.sessionId === sessionId) : undefined;
}

export function presenceOf(sh: Sharing | undefined, sessionId: string): SessionPresence | undefined {
  return sh?.presence.find((p) => p.sessionId === sessionId);
}

/** A viewer as presence tells of them, by their owner id. */
export function viewerOf(p: SessionPresence | undefined, ownerId: string): SessionViewer | undefined {
  return p?.viewers.find((v) => v.person?.ownerId === ownerId);
}

/** The people a session's top bar shows, others than this owner: for its owner, who it is shared with; for an observer, its owner and the other observers. */
export type Face = { person: SharePerson; online: boolean };

export function facesFor(sh: Sharing | undefined, sessionId: string, me: string): Face[] {
  const p = presenceOf(sh, sessionId);
  const shared = sharedSession(sh, sessionId);
  if (shared) {
    const out: Face[] = [];
    if (shared.sharer) out.push({ person: shared.sharer, online: p?.ownerOnline === true });
    for (const v of p?.viewers ?? []) if (v.person && v.person.ownerId !== me) out.push({ person: v.person, online: v.online });
    return out;
  }
  return sharesOf(sh, sessionId).flatMap((s) => (s.person ? [{ person: s.person, online: viewerOf(p, s.person.ownerId)?.online === true }] : []));
}

/** A person's name as shown: their nickname, else the start of their owner id. */
export function personName(p: SharePerson | undefined): string {
  return p?.name || (p?.ownerId ?? "").slice(0, 8);
}

/** The share's people, grouped by person, for Settings: each person with the sessions shared with them. */
export function sharesByPerson(sh: Sharing | undefined): { person: SharePerson; shares: Share[] }[] {
  const by = new Map<string, { person: SharePerson; shares: Share[] }>();
  for (const s of sh?.shares ?? []) {
    if (!s.person) continue;
    const g = by.get(s.person.ownerId) ?? { person: s.person, shares: [] };
    g.shares.push(s);
    by.set(s.person.ownerId, g);
  }
  return [...by.values()].sort((a, b) => personName(a.person).localeCompare(personName(b.person)));
}

/** An avatar URL safe to load: https only. */
export function avatarSrc(p: SharePerson | undefined): string {
  const s = (p?.avatarUrl ?? "").trim();
  return s && URL.canParse(s) && new URL(s).protocol === "https:" ? s : "";
}
