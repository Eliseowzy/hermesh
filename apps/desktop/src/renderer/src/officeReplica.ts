import type { OfficeStatus } from "@hermesh/her-protocol";
import manifest from "../../../../../third_party/betteroffice/manifest.json";
import { openRecord } from "./officeDraft";
import type { WorkbookSource } from "./workbookRpc";

// Word exposes its Worker replica through .async, Slides exposes it directly.
type Replica = {
  async?: Replica;
  encodeStateVector(): Uint8Array | Promise<Uint8Array>;
  applyUpdate(update: Uint8Array): unknown;
  onUpdate(fn: (update: Uint8Array, origin: "local" | "remote") => void): () => void;
};
export type OfficeCollaboration = { initialUpdate: Uint8Array; onReplica(replica: Replica | null): void };
export type SyncState = { status: OfficeStatus; pending: boolean; writing: boolean; error: string; ready: boolean };
type Journal = { epoch: string; updates: string[] };

function encode(bytes: Uint8Array) {
  let data = "";
  for (let i = 0; i < bytes.length; i += 16384) data += String.fromCharCode(...bytes.subarray(i, i + 16384));
  return btoa(data);
}

function decode(data: string) {
  return Uint8Array.from(atob(data), c => c.charCodeAt(0));
}

export async function openReplica({ session, path, rpc }: WorkbookSource, scope: string, notify: (state: SyncState) => void) {
  const location = { session_id: session, path };
  const opened = await rpc.request("office/open", location);
  if (opened.engine !== `betteroffice ${manifest.commit.slice(0, 9)}`) throw new Error("Incompatible Office replica");
  const target = { ...location, epoch: opened.epoch };
  const record = await openRecord<Journal>(["office-yrs-v1", scope, session, path]);
  if (record.saved && record.saved.epoch !== target.epoch) throw new Error("Office baseline changed. Pending changes retained on this device.");
  const updates = record.saved?.updates ?? [];
  let status = opened.status;
  let error = "";
  let closed = false;
  let reconnecting = false;
  let retired = false;
  let ready = false;
  let busy = false;
  let saveRequested = false;
  let writes = 0;
  let inputTimer: number | undefined;
  let inputTicket = 0;
  let flushing = false;
  let storageError = "";
  let disk = Promise.resolve();
  let known: number | undefined;
  let timer: number | undefined;
  let replica: Replica | undefined;
  let unsubscribe: (() => void) | undefined;

  function report() {
    if (!closed) notify({ status, pending: !!updates.length, writing: flushing || writes > 0, error: storageError || error, ready });
  }

  // Queue writes independently of the network. A late acknowledgement may
  // remove its own prefix only, including when the editor is being closed.
  function persist() {
    const value = updates.length ? { epoch: target.epoch, updates: updates.slice() } : null;
    writes++;
    report();
    disk = disk.then(() => record.write(value)).then(
      () => { storageError = ""; },
      e => { storageError = String(e); },
    ).finally(() => {
      writes--;
      report();
    });
  }

  // The editor may still have admitted keystrokes when the first IDB write
  // completes. Vector reads fence Worker input. Publish "saved" only after
  // that fence and the writes it produced, including while disconnected.
  function flushInput() {
    const peer = replica;
    if (!peer || closed) return;
    const ticket = ++inputTicket;
    window.clearTimeout(inputTimer);
    flushing = true;
    report();
    const settle = async () => {
      try {
        await peer.encodeStateVector();
        await disk;
      } catch (e) {
        if (peer === replica) error = String(e);
      } finally {
        if (ticket === inputTicket) {
          flushing = false;
          report();
        }
      }
    };
    inputTimer = window.setTimeout(() => { void settle(); }, 100);
  }

  function schedule(delay = 800) {
    window.clearTimeout(timer);
    if (!closed && !retired && ready && navigator.onLine) timer = window.setTimeout(() => { void pull(); }, delay);
  }

  async function pull() {
    const peer = replica;
    if (!peer || closed || retired || !ready || busy || !navigator.onLine) return;
    busy = true;
    window.clearTimeout(timer);
    try {
      if (reconnecting) {
        const transport = rpc;
        const fresh = await transport.request("office/open", location);
        if (closed || peer !== replica || transport !== rpc) return;
        if (fresh.epoch !== target.epoch || fresh.engine !== opened.engine) {
          retired = true;
          throw new Error("Office baseline changed. Export the current copy before reopening.");
        }
        reconnecting = false;
        known = undefined;
      }
      do {
        await disk;
        if (closed || peer !== replica || storageError) return;
        const vector = encode(await peer.encodeStateVector());
        await disk;
        if (closed || peer !== replica || reconnecting || storageError) return;
        const update = updates[0];
        const reply = await rpc.request("office/sync", { target, state_vector: vector, update, known_revision: known });
        if (closed || peer !== replica) return;
        if (reply.update && reply.update !== "AAA=") await peer.applyUpdate(decode(reply.update));
        if (closed || peer !== replica) return;
        if (update) {
          updates.shift();
          persist();
        }
        status = reply.status;
        known = reply.status.revision;
        error = "";
        report();
      } while (updates.length && navigator.onLine);
      if ((saveRequested || status.dirty) && !status.conflict && !closed && !reconnecting && !updates.length && navigator.onLine) {
        saveRequested = false;
        status = await rpc.request("office/save", target);
        report();
      }
    } catch (e) {
      if (typeof e === "object" && e && "kind" in e && e.kind === "disconnected") reconnecting = true;
      error = String(e);
      report();
    } finally {
      busy = false;
      if (error || storageError || status.conflict || !navigator.onLine) saveRequested = false;
      schedule(error ? 3000 : saveRequested || (updates.length && !storageError) ? 0 : 800);
    }
  }

  const reconnect = () => {
    reconnecting = true;
    saveRequested = false;
    schedule(0);
  };
  window.addEventListener("online", reconnect);
  const collaboration: OfficeCollaboration = {
    initialUpdate: decode(opened.state),
    onReplica(value) {
      unsubscribe?.();
      ready = false;
      replica = value?.async ?? value ?? undefined;
      const peer = replica;
      if (!peer || closed) return;
      const restore = updates.slice();
      unsubscribe = peer.onUpdate((update, origin) => {
        if (origin !== "local" || closed || !update.length) return;
        flushInput();
        updates.push(encode(update));
        persist();
        schedule(20);
      });
      void (async () => {
        for (const update of restore) {
          if (closed || peer !== replica) return;
          await peer.applyUpdate(decode(update));
        }
        if (closed || peer !== replica) return;
        ready = true;
        known = undefined;
        report();
        schedule(0);
      })().catch(e => { error = String(e); report(); });
    },
  };
  return {
    file: decode(opened.source), collaboration, flushInput, target,
    refresh(next: OfficeStatus) {
      if (next.revision > status.revision) status = next;
      known = undefined;
      report();
      schedule(0);
    },
    setTransport(next: WorkbookSource["rpc"]) {
      if (next === rpc) return;
      rpc = next;
      reconnect();
    },
    save() {
      if (navigator.onLine && ready && !storageError && !status.conflict) {
        saveRequested = true;
        void pull();
      }
      return false;
    },
    close() {
      closed = true;
      window.clearTimeout(inputTimer);
      unsubscribe?.();
      window.clearTimeout(timer);
      window.removeEventListener("online", reconnect);
    },
  };
}
