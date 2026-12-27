import { ConnectError, Code } from "@connectrpc/connect";
import type { SharePerson } from "@hermesh/proto/local";
import type { PublishedSessionViewer } from "@hermesh/proto/publish";

/** Someone on a page's list as the app draws people. */
export function viewerPerson(v: PublishedSessionViewer): SharePerson {
  return { $typeName: "hermesh.local.v1.SharePerson", ownerId: v.viewerId, name: v.name || v.email || v.accountHint, avatarUrl: v.avatarUrl, accountHint: v.accountHint, provider: v.provider };
}

const refusals = new Map<Code, "errors.full" | "errors.outdated" | "errors.unavailable" | "errors.gone">([
  [Code.ResourceExhausted, "errors.full"],
  [Code.FailedPrecondition, "errors.outdated"],
  [Code.Unavailable, "errors.unavailable"],
  [Code.DeadlineExceeded, "errors.unavailable"],
  [Code.NotFound, "errors.gone"],
]);

/** What to say of a call the center refused, as a key of share:web; undefined to say its own words. */
export function publishErrorKey(e: unknown, adding = false) {
  const { code } = ConnectError.from(e);
  if (adding && code === Code.ResourceExhausted) return "errors.people";
  if (adding && code === Code.InvalidArgument) return "errors.email";
  return refusals.get(code);
}
