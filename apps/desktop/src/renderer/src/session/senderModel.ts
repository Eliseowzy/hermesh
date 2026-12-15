import type { TranscriptActorKind } from "@hermesh/core";
import type { Client } from "@hermesh/proto/local";

export type UserSenderInput = {
  asker: string;
  person?: string;
  actorKind?: TranscriptActorKind;
  actorLabel?: string;
};

export type UserSenderPeople = {
  me: string;
  owner?: string;
};

export type ResolvedUserSender =
  | { kind: "self" }
  | { kind: "human"; id: string; name: string }
  | { kind: "agent"; name: string; client?: Client; isHer: boolean; disconnected: boolean };

/**
 * Resolves who sent a prompt bubble or turn (Scheme A):
 * - Current viewer's own messages render without a header in the primary bubble.
 * - Other humans (collaborators, or the owner in a shared session) render in a quiet bubble with their avatar and name.
 * - Her and external agents render in a quiet bordered bubble with their avatar/neutral robot icon, name, and Agent pill,
 *   never misclassifying collaborators as disconnected agents or falling back to a single-character "已" avatar.
 */
export function resolveUserSender(
  input: UserSenderInput,
  starter: string,
  clients: readonly Client[],
  people: UserSenderPeople,
  disconnectedLabel: string,
): ResolvedUserSender {
  const by = input.asker || starter || "owner";
  const isPerson = input.person !== undefined || input.actorKind === "person";
  if (isPerson) {
    if (people.me !== "" && input.asker === people.me) return { kind: "self" };
    return {
      kind: "human",
      id: input.asker,
      name: input.person || input.actorLabel || input.asker.slice(0, 8),
    };
  }

  const isOwner = input.actorKind === "owner" || (input.actorKind === undefined && by === "owner");
  if (isOwner) {
    if (people.owner) return { kind: "human", id: "", name: people.owner };
    return { kind: "self" };
  }

  const client = clients.find((c) => c.clientId === by);
  const isHer = input.actorKind === "her" || (client !== undefined && client.herMachineId !== "");
  const name = isHer ? "Her" : (client?.label || input.actorLabel || disconnectedLabel);
  const disconnected = !people.owner && !isHer && client === undefined;
  return { kind: "agent", name, client, isHer, disconnected };
}
