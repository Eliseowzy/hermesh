type Snapshot = { bytes: Uint8Array; hash: string };
export type CellDraft = { text: string; location: string; target: string };

async function fingerprint(bytes: Uint8Array) {
  const digest = await crypto.subtle.digest("SHA-256", bytes.slice());
  return Array.from(new Uint8Array(digest), b => b.toString(16).padStart(2, "0")).join("");
}

async function transaction<T>(mode: IDBTransactionMode, run: (store: IDBObjectStore) => IDBRequest<T>) {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const open = indexedDB.open("office-copies", 1);
    open.onupgradeneeded = () => open.result.createObjectStore("drafts");
    open.onsuccess = () => resolve(open.result);
    open.onerror = () => reject(open.error);
  });
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction("drafts", mode, { durability: "strict" });
      const request = run(tx.objectStore("drafts"));
      tx.oncomplete = () => resolve(request.result);
      tx.onabort = () => reject(tx.error ?? new Error("Office draft changed in another editor"));
    });
  } finally {
    db.close();
  }
}

/** Never overwrite or discard a newer draft from another tab. */
export async function openRecord<T extends object>(key: string[]) {
  type Record = T & { revision: string };
  const saved = await transaction<Record | undefined>("readonly", store => store.get(key));
  let revision = saved?.revision;
  return {
    saved,
    async write(value: T | null) {
      const next = value && { ...value, revision: crypto.randomUUID() };
      await transaction<Record | undefined>("readwrite", store => {
        const request = store.get(key);
        request.onsuccess = () => {
          if (request.result?.revision !== revision) store.transaction.abort();
          else if (next) store.put(next, key);
          else store.delete(key);
        };
        return request;
      });
      revision = next?.revision;
    },
  };
}

export function openCellDraft(scope: string, session: string, path: string) {
  return openRecord<CellDraft>(["cell", scope, session, path]);
}

export async function openDraft(scope: string, source: Uint8Array) {
  const { saved, write } = await openRecord<Snapshot>([scope, await fingerprint(source)]);
  if (saved && saved.hash !== await fingerprint(saved.bytes)) throw new Error("Damaged Office draft");
  return {
    bytes: saved?.bytes,
    async write(bytes: Uint8Array) {
      await write({ bytes, hash: await fingerprint(bytes) });
    },
  };
}
