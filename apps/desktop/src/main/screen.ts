import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { LocalService } from "@hermesh/proto/local";
import type { WebContents } from "electron";
import crypto from "node:crypto";
import net from "node:net";
import type { ScreenStreamEvent } from "../shared/bridge";
import { socketPath } from "./paths";

const KIND_VIDEO = 0x76;
const KIND_STATE = 0x65;
const KIND_STATUS = 0x70;
const KIND_INPUT = 0x69;
const KIND_MOVE = 0x6d;
const KIND_KEYFRAME = 0x6b;

type ActiveStream = {
  socket: net.Socket;
  sender: WebContents;
  closedByCaller: boolean;
  dispose: () => void;
};

const streams = new Map<string, ActiveStream>();

function localService() {
  return createClient(
    LocalService,
    createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } }),
  );
}

function emit(sender: WebContents, ev: ScreenStreamEvent) {
  if (!sender.isDestroyed()) sender.send("screen-stream", ev);
}

/**
 * Requests a single-use screen ticket from hermeshd (confirmed via Hermesh Signer),
 * upgrades a loopback connection to `hermesh-screen`, and forwards length-prefixed
 * video, state, and status frames to the owning renderer WebContents.
 */
export async function startScreenStream(sender: WebContents, machineId: string, viewerName: string): Promise<string> {
  const { port, token } = await localService().openScreenTicket({ machineId });
  if (!port || !token) throw new Error("screen ticket unavailable");
  const sessionKey = crypto.randomUUID();

  return await new Promise<string>((resolve, reject) => {
    const socket = net.createConnection({ host: "127.0.0.1", port });
    socket.setNoDelay(true);

    let upgraded = false;
    let settled = false;
    let lastReason = "";
    let buf: Buffer = Buffer.alloc(0);

    const onOwnerGone = () => stopScreenStream(sender, sessionKey);
    sender.once("destroyed", onOwnerGone);
    sender.once("did-start-loading", onOwnerGone);

    const entry: ActiveStream = {
      socket,
      sender,
      closedByCaller: false,
      dispose: () => {
        sender.removeListener("destroyed", onOwnerGone);
        sender.removeListener("did-start-loading", onOwnerGone);
      },
    };
    streams.set(sessionKey, entry);

    const failBeforeUpgrade = (reason: string) => {
      if (settled) return;
      settled = true;
      streams.delete(sessionKey);
      entry.dispose();
      socket.destroy();
      reject(new Error(reason));
    };

    const parseFrames = () => {
      while (buf.length >= 5) {
        const n = buf.readUInt32BE(0);
        if (n < 1 || n > 16 * 1024 * 1024) {
          socket.destroy();
          return;
        }
        if (buf.length < 4 + n) break;
        const kind = buf[4]!;
        const payload = buf.subarray(5, 4 + n);
        buf = buf.length === 4 + n ? Buffer.alloc(0) : Buffer.from(buf.subarray(4 + n));

        if (kind === KIND_VIDEO) {
          if (payload.length > 9) {
            emit(sender, { sessionKey, kind: "video", key: payload[0] === 1, data: new Uint8Array(payload.subarray(9)) });
          }
        } else if (kind === KIND_STATE) {
          emit(sender, { sessionKey, kind: "state", data: new Uint8Array(payload) });
        } else if (kind === KIND_STATUS) {
          const text = payload.toString("utf8");
          try {
            const parsed = JSON.parse(text) as { phase?: string; error?: string };
            if (parsed.phase === "failed" && parsed.error) lastReason = parsed.error;
          } catch {}
          emit(sender, { sessionKey, kind: "status", data: text });
        }
      }
    };

    socket.on("connect", () => {
      if (entry.closedByCaller || sender.isDestroyed()) {
        failBeforeUpgrade("cancelled");
        return;
      }
      const qs = new URLSearchParams({ name: viewerName || "Hermesh", pointer: "0" }).toString();
      const req =
        `GET /screen/${encodeURIComponent(machineId)}?${qs} HTTP/1.1\r\n` +
        `Host: 127.0.0.1\r\n` +
        `Authorization: Bearer ${token}\r\n` +
        `Connection: Upgrade\r\n` +
        `Upgrade: hermesh-screen\r\n\r\n`;
      socket.write(req);
    });

    socket.on("data", (chunk: Buffer) => {
      buf = buf.length === 0 ? chunk : Buffer.concat([buf, chunk]);
      if (!upgraded) {
        const idx = buf.indexOf("\r\n\r\n");
        if (idx === -1) {
          if (buf.length > 16384) failBeforeUpgrade("invalid screen response");
          return;
        }
        const head = buf.subarray(0, idx).toString("utf8");
        const rest = buf.subarray(idx + 4);
        if (!head.startsWith("HTTP/1.1 101")) {
          const body = rest.toString("utf8").trim();
          const firstLine = head.split("\r\n")[0] ?? "refused";
          failBeforeUpgrade(body || firstLine);
          return;
        }
        upgraded = true;
        settled = true;
        buf = rest.length === 0 ? Buffer.alloc(0) : Buffer.from(rest);
        resolve(sessionKey);
      }
      parseFrames();
    });

    socket.on("error", (err) => {
      if (!upgraded) {
        failBeforeUpgrade(err.message || "connection failed");
      }
    });

    socket.on("close", () => {
      streams.delete(sessionKey);
      entry.dispose();
      if (!upgraded) {
        failBeforeUpgrade(lastReason || "connection closed before upgrade");
        return;
      }
      if (!entry.closedByCaller) {
        emit(sender, { sessionKey, kind: "closed", reason: lastReason });
      }
    });
  });
}

export function sendScreenMessage(sender: WebContents, sessionKey: string, kind: number, payload: Uint8Array) {
  if (kind !== KIND_INPUT && kind !== KIND_MOVE && kind !== KIND_KEYFRAME) return;
  const entry = streams.get(sessionKey);
  if (!entry || entry.sender !== sender || entry.closedByCaller || entry.socket.destroyed) return;
  const frame = Buffer.allocUnsafe(5 + payload.byteLength);
  frame.writeUInt32BE(1 + payload.byteLength, 0);
  frame[4] = kind;
  if (payload.byteLength > 0) frame.set(payload, 5);
  entry.socket.write(frame);
}

export function stopScreenStream(sender: WebContents, sessionKey: string) {
  const entry = streams.get(sessionKey);
  if (!entry || entry.sender !== sender) return;
  entry.closedByCaller = true;
  streams.delete(sessionKey);
  entry.dispose();
  entry.socket.destroy();
}
