import { app, ipcMain, type IpcMainInvokeEvent } from "electron";
import { spawn, type ChildProcess } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { mainWindow, settingsWindow } from "./windows";

// Single-byte commands deliberately cannot carry tasks, approvals or credentials.
export function registerPilot(trusted: (e: IpcMainInvokeEvent) => boolean) {
  const marker = path.join(app.getPath("userData"), "pilot-enabled");
  const root = app.isPackaged ? path.join(process.resourcesPath, "..", "Helpers") :
    process.env.HERMESH_PILOT_DEV_DIR || path.resolve(import.meta.dirname, "../../../pilot/macos/.build/assistant");
  const binary = path.join(root, "Her Pilot.app/Contents/MacOS/PilotAssistant");
  let child: ChildProcess | undefined;
  const enabled = () => fs.existsSync(marker);
  let pending: ((ok: boolean) => void) | undefined;
  const stop = () => {
    pending?.(false);
    const active = child;
    if (!active) return;
    child = undefined;
    active.stdin?.end("X");
    setTimeout(() => { if (active.exitCode === null && active.signalCode === null) active.kill(); }, 1200).unref();
  };
  app.on("before-quit", stop);
  ipcMain.handle("pilot", (event, op: unknown) => {
    const settings = settingsWindow()?.webContents;
    const main = mainWindow()?.webContents;
    if (!trusted(event) || event.senderFrame !== event.sender.mainFrame ||
        (event.sender !== settings && event.sender !== main)) return false;
    if (op === "status") return enabled();
    if (op === "enable" || op === "disable") {
      if (event.sender !== settings) return false;
      if (op === "disable") {
        stop();
        fs.rmSync(marker, { force: true });
      } else fs.writeFileSync(marker, "1", { mode: 0o600 });
      main?.send("pilot-enabled", enabled());
      return true;
    }
    if (op === "settings" ? event.sender !== settings : op !== "show" || !enabled()) return false;
    if (pending) return false;
    if (!child) {
      if (!fs.existsSync(binary)) return false;
      const proc = spawn(binary, [], { stdio: ["pipe", "pipe", "ignore"], env: {
        HOME: app.getPath("home"), TMPDIR: app.getPath("temp"), LANG: process.env.LANG,
      } });
      child = proc;
      const release = () => {
        if (child !== proc) return;
        child = undefined;
        pending?.(false);
      };
      proc.stdout.on("data", (data: Buffer) => {
        if (child === proc && data.toString() === "R") pending?.(true);
      });
      proc.once("exit", release);
      proc.once("error", release);
      proc.stdin.on("error", () => proc.kill());
    }
    const input = child.stdin;
    if (!input?.writable) return false;
    return new Promise<boolean>((resolve) => {
      const timer = setTimeout(stop, 5000);
      pending = (ok) => {
        clearTimeout(timer);
        pending = undefined;
        resolve(ok);
      };
      input.write(op === "show" ? "S" : enabled() ? "C" : "D");
    });
  });
}
