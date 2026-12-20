import { createContext, useCallback, useContext, useEffect, useState } from "react";
import type { ReadingPlace, ReadingSetParams } from "@hermesh/her-protocol";
import type { Her } from "./context";

// Where the owner left off in the files Her sent (docs/her-reading.md §3), kept on Her's machine for every device: a
// file opens where it was last left, on this Mac or another device, and its card says how far it was read. A place
// is written when a file is left, never while it is read; a place left while Her could not be reached waits here and
// goes with the next one that can.

/** A file as Her sent it: its content when known, else where it is. */
export type ReadFile = { path: string; sha256?: string | null };
/** How far through a file, in ten-thousandths (10000 is its end), and the page of a PDF. */
export type Place = { at: number; page?: number };

const keyOf = (f: ReadFile) => (f.sha256 ? `sha256:${f.sha256}` : `path:${f.path}`);
export const END = 10_000;

/** Places not sent yet, by Her (environment and bot) and file: they outlive the page. */
const waiting = new Map<string, Map<string, ReadingSetParams>>();

export type Reading = {
  placeOf: (f: ReadFile) => Place | undefined;
  leave: (f: ReadFile, place: Place) => void;
};

/** The places of `bot`'s files, read again whenever its row says one moved (`reading_latest`). */
export function useReadingPlaces(call: Her["call"], scope: string, bot: string | undefined, latest: number): Reading {
  const [places, setPlaces] = useState<Map<string, Place>>(new Map());
  const send = useCallback(
    (p: ReadingSetParams) => {
      const mine = waiting.get(scope) ?? new Map<string, ReadingSetParams>();
      waiting.set(scope, mine);
      const key = keyOf(p);
      mine.set(key, p);
      call("reading/set", p).then(
        () => mine.get(key) === p && mine.delete(key),
        () => {},
      );
    },
    [call, scope],
  );
  useEffect(() => {
    if (!bot) return;
    let live = true;
    // What waits goes first, so the list read next has it.
    for (const p of waiting.get(scope)?.values() ?? []) send(p);
    call("reading/list", { bot_id: bot }).then(
      (r) => {
        if (!live) return;
        const next = new Map<string, Place>(r.places.map((p: ReadingPlace) => [keyOf({ path: p.path, sha256: p.sha256 ?? undefined }), { at: p.at, page: p.page ?? undefined }]));
        for (const [key, p] of waiting.get(scope) ?? []) next.set(key, { at: p.at, page: p.page ?? undefined });
        setPlaces(next);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [call, scope, bot, latest, send]);
  const placeOf = useCallback((f: ReadFile) => places.get(keyOf(f)), [places]);
  const leave = useCallback(
    (f: ReadFile, place: Place) => {
      if (!bot) return;
      const at = Math.max(0, Math.min(END, Math.round(place.at)));
      setPlaces((old) => new Map(old).set(keyOf(f), { at, page: place.page }));
      send({ bot_id: bot, path: f.path, sha256: f.sha256, at, page: place.page });
    },
    [bot, send],
  );
  return { placeOf, leave };
}

export const ReadingContext = createContext<Reading | null>(null);
export const useReading = () => useContext(ReadingContext);

/** A whole percentage of a place, for its card: none for a file not begun or read to its end. */
export function readPercent(place: Place | undefined): number | null {
  if (!place) return null;
  const pct = Math.round(place.at / 100);
  return pct > 0 && pct < 100 ? pct : null;
}

/** How far a scrolled element is through what it shows, in ten-thousandths: all of it when it fits. */
export function scrolledAt(el: HTMLElement): number {
  const room = el.scrollHeight - el.clientHeight;
  return room > 0 ? Math.round((el.scrollTop / room) * END) : END;
}
