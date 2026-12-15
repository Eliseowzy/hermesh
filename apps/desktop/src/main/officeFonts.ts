import { spawn } from "node:child_process";
import { createInterface } from "node:readline";

// Keep the local font index in one worker. Never forward a document path or
// a renderer-supplied operation to the worker.
export function officeFonts(binary: string) {
  let worker: ReturnType<typeof start> | undefined;
  function start() {
    const child = spawn(binary, ["deck-worker"], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true });
    const pending = new Map<number, (data: Uint8Array | null) => void>();
    let next = 0;
    const stop = () => {
      if (worker !== child) return;
      worker = undefined;
      for (const done of pending.values()) done(null);
      pending.clear();
      child.kill();
    };
    child.once("error", stop);
    child.once("close", stop);
    child.stdin.on("error", stop);
    const replies = createInterface({ input: child.stdout });
    replies.on("line", line => {
      try {
        const { id, ok } = JSON.parse(line) as { id: number; ok?: string };
        pending.get(id)?.(ok ? Buffer.from(ok, "base64") : null);
        pending.delete(id);
      } catch {
        stop();
      }
    });
    return Object.assign(child, {
      read(family: string, bold: boolean, italic: boolean) {
        return new Promise<Uint8Array | null>(resolve => {
          const id = ++next;
          const timer = setTimeout(stop, 15000);
          pending.set(id, bytes => { clearTimeout(timer); resolve(bytes); });
          child.stdin.write(JSON.stringify({ id, op: "font", family, bold, italic }) + "\n");
        });
      },
    });
  }
  return (family: string, bold: boolean, italic: boolean) => {
    if (typeof family !== "string" || !family.trim() || family.length > 256 || typeof bold !== "boolean" || typeof italic !== "boolean") return null;
    return (worker ??= start()).read(family, bold, italic);
  };
}
