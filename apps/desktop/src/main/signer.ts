import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { language } from "@hermesh/core";
import { LocalService } from "@hermesh/proto/local";
import { app } from "electron";
import { spawn, type ChildProcess } from "node:child_process";
import fs from "node:fs";
import { world, worldListeners } from "./notify";
import { dataDir, socketPath } from "./paths";
import { platform } from "./platform";
import { followExternalSigner } from "./signerWatch";

let busy = false;
let signer: ChildProcess | undefined;
let wake: (() => void) | undefined;
export const signerListeners = new Set<() => void>();
export const signerBusy = () => busy;
/** Starts the child signer (macOS) or installed signer task (Windows) immediately if waiting on restart backoff. */
export const wakeSigner = () => wake?.();

/** Whether a signer watches hermeshd's requests, within wait ms. */
export async function signerWatching(wait: number): Promise<boolean> {
  const local = createClient(LocalService, createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } }));
  for (const end = Date.now() + wait; ; ) {
    try {
      if ((await local.getStatus({})).signer?.connected) return true;
    } catch {
      // hermeshd not answering yet
    }
    if (Date.now() > end) return false;
    await new Promise((r) => setTimeout(r, 200));
  }
}
function setBusy(value: boolean) {
  if (busy === value) return;
  busy = value;
  signerListeners.forEach((f) => f());
}
/** Bring the existing approval forward without accepting or rejecting it. */
export function showSigner() {
  if (signer) signer.kill("SIGUSR1");
  else if (platform.token !== "mac") {
    const local = createClient(LocalService, createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } }));
    local.showSigner({}).catch((e) => console.warn("show the signer:", e));
  }
}

// The signer holds the root key and shows what is signed. It talks only
// to hermeshd; we just keep it running, where it is the app's child (macOS).
export function keepSignerRunning(socket: string): () => void {
  if (platform.token !== "mac") {
    // Not the app's child (docs/windows.md §7.3, docs/linux.md §7.3): hermeshd tells whether it waits on the owner.
    // On Linux the signer asks the app's own process, a new one at each start: once there is an owner, it is told.
    // On Windows its scheduled task runs from logon; should it stop, the app starts the task again.
    const external = followExternalSigner({
      token: platform.token,
      getStatus: () => world.status,
      setBusy,
      readyLinuxSigner: () => {
        platform.readySigner().catch((e) => console.warn("the signer:", e));
      },
      startWindowsSigner: () => platform.startSigner(),
    });
    wake = external.wake;
    worldListeners.add(external.update);
    external.update();
    return () => {
      wake = undefined;
      external.stop();
      worldListeners.delete(external.update);
    };
  }
  const program = platform.signer(language());
  if (!program || !fs.existsSync(program.bin)) {
    console.warn(`signer not found${program ? ` at ${program.bin}` : ""}; signing requests will wait`);
    return () => {};
  }
  // Test runs pass extra flags (a software key, a scripted decision).
  const extra = !app.isPackaged && process.env.HERMESH_SIGNER_ARGS ? process.env.HERMESH_SIGNER_ARGS.split(" ").filter(Boolean) : [];
  let child: ChildProcess | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let delay = 1000;
  const start = () => {
    const began = Date.now();
    // The signer keeps its files in the same data directory as the app, and speaks its language.
    setBusy(true); // Until the signer reports its initial state.
    child = spawn(program.bin, ["--socket", socket, "--parent-pid", String(process.pid), ...program.args, ...extra], {
      stdio: ["ignore", "pipe", "inherit"],
      env: { ...process.env, HERMESH_DATA_DIR: dataDir() },
    });
    signer = child;
    let output = "";
    child.stdout?.on("data", (data: Buffer) => {
      output += data.toString();
      const lines = output.split("\n");
      output = lines.pop() ?? "";
      for (const line of lines) {
        if (line === "HERMESH_SIGNER_BUSY=1") setBusy(true);
        else if (line === "HERMESH_SIGNER_BUSY=0") setBusy(false);
        else console.log(line);
      }
    });
    child.on("exit", (code, signal) => {
      signer = undefined;
      setBusy(!stopped);
      if (stopped) return;
      if (Date.now() - began > 60_000) delay = 1000;
      console.warn(`signer exited (${code ?? signal}); restarting in ${delay} ms`);
      retry = setTimeout(() => {
        retry = undefined;
        start();
      }, delay);
      delay = Math.min(delay * 2, 30_000);
    });
  };
  wake = () => {
    if (!retry || stopped) return;
    clearTimeout(retry);
    retry = undefined;
    delay = 1000;
    start();
  };
  start();
  return () => {
    stopped = true;
    wake = undefined;
    if (retry) clearTimeout(retry);
    retry = undefined;
    child?.kill();
  };
}
