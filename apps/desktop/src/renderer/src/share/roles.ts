import { create } from "@bufbuild/protobuf";
import { ShareRole } from "@hermesh/proto/identity";
import { SharePersonSchema, type SharePerson, type Sharing } from "@hermesh/proto/local";

// Collaborators' roles and names (docs/collaboration-collaborator.md §3); apart from model.ts, which tests load without the generated code.

/** The roles a share gives, in the order menus list them. */
export const shareRoles = [ShareRole.OBSERVER, ShareRole.COLLABORATOR, ShareRole.COLLABORATOR_DIRECT] as const;

/** The key of a role's words under share:role.* and share:roleNote.*; one this version doesn't know is read as observing. */
export function roleKey(r: ShareRole | undefined): "observer" | "collabReview" | "collabDirect" {
  return r === ShareRole.COLLABORATOR ? "collabReview" : r === ShareRole.COLLABORATOR_DIRECT ? "collabDirect" : "observer";
}

/** Whether a role writes in the session: each message waiting for the owner, or sent at once. */
export function collaborates(r: ShareRole | undefined): boolean {
  return r === ShareRole.COLLABORATOR || r === ShareRole.COLLABORATOR_DIRECT;
}

/** A person by their owner id, as this owner's sharing knows them (for their picture); else by the name a session recorded. */
export function personById(sh: Sharing | undefined, id: string, label: string): SharePerson {
  const known = [
    ...(sh?.shares.map((s) => s.person) ?? []),
    ...(sh?.sharedWithMe.map((s) => s.sharer) ?? []),
    ...(sh?.presence.flatMap((p) => p.viewers.map((v) => v.person)) ?? []),
  ].find((p) => p?.ownerId === id);
  return known ?? create(SharePersonSchema, { ownerId: id, name: label });
}
