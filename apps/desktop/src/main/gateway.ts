import http from "node:http";
import { Readable } from "node:stream";

// The renderer reaches hermeshd only through here: requests to
// app://hermesh/api/<service>/<method> are forwarded to the daemon's Unix
// socket. Signing requests are the signer's alone, so those two methods are
// never forwarded.
const services = new Set([
  "hermesh.local.v1.LocalService",
  "hermesh.session.v1.SessionService",
]);
const blocked = new Set(["WatchSigningRequests", "CompleteSigningRequest", "ReportLocalUpdate"]);
const joinMethods = new Set(["Setup", "RequestJoin", "WaitJoin", "ConfirmJoin"]);
const forwardedHeaders = ["content-type", "connect-protocol-version", "connect-timeout-ms", "connect-content-encoding", "connect-accept-encoding"];

let open = 0;
let openJoin = 0;
let paused = false;
const active = new Set<() => void>();
/** Upstream requests in flight (for tests: a cancelled stream must not leak). */
export const openUpstream = () => open;
/** Whether a setup or device-join RPC is currently in flight through the gateway. */
export const joinInFlight = () => openJoin > 0;

/** Pauses forwarding and drops open streams while the user has stopped hermeshd. */
export function setGatewayPaused(on: boolean) {
  paused = on;
  if (on) {
    for (const drop of active) drop();
  }
}

const calls = new Map<string, number>();
let bytesUp = 0;
let bytesDown = 0;
let streamErrors = 0;
/** The calls forwarded so far, by method (for tests: idle windows make none, docs/state-sync.md §8). */
export const forwardedCalls = () => Object.fromEntries(calls);
export const gatewayPerfStats = () => ({
  openUpstream: open,
  bytesUp,
  bytesDown,
  streamErrors,
  calls: Object.fromEntries(calls),
});

export function allowed(apiPath: string): boolean {
  const m = /^\/([\w.]+)\/(\w+)$/.exec(apiPath);
  return m !== null && services.has(m[1]!) && !blocked.has(m[2]!);
}

export async function forward(req: Request, apiPath: string, socket: string, cors: Record<string, string>): Promise<Response> {
  if (req.method === "OPTIONS") return new Response(null, { status: 204, headers: cors });
  if (req.method !== "POST" || !allowed(apiPath)) return new Response("not allowed", { status: 403, headers: cors });
  if (paused) {
    return new Response(JSON.stringify({ code: "unavailable", message: "hermeshd: stopped" }), {
      status: 503,
      headers: { ...cors, "content-type": "application/json" },
    });
  }
  const method = apiPath.slice(apiPath.lastIndexOf("/") + 1);
  calls.set(method, (calls.get(method) ?? 0) + 1);
  const body = Buffer.from(await req.arrayBuffer());
  bytesUp += body.length;
  const headers: Record<string, string> = { "content-length": String(body.length) };
  for (const h of forwardedHeaders) {
    const v = req.headers.get(h);
    if (v) headers[h] = v;
  }
  return new Promise<Response>((resolve) => {
    const joining = joinMethods.has(method);
    open++;
    if (joining) openJoin++;
    let done = false;
    let up: http.ClientRequest | undefined;
    let down: http.IncomingMessage | undefined;
    const drop = () => {
      down?.destroy(new Error("hermeshd stopped"));
      up?.destroy();
    };
    const onAbort = () => up?.destroy();
    const finish = () => {
      active.delete(drop);
      req.signal?.removeEventListener("abort", onAbort);
      if (!done) {
        done = true;
        open--;
        if (joining) openJoin--;
      }
    };
    up = http.request({ socketPath: socket, path: apiPath, method: "POST", headers, agent: false }, (res) => {
      down = res;
      const sock = res.socket;
      const startRead = sock?.bytesRead ?? 0;
      res.on("close", () => {
        bytesDown += Math.max(0, (sock?.bytesRead ?? startRead) - startRead);
        finish();
      });
      const out = new Headers(cors);
      for (const [k, v] of Object.entries(res.headers)) {
        if (typeof v === "string" && (k.startsWith("connect-") || k === "content-type" || k.startsWith("grpc-"))) out.set(k, v);
      }
      const stream = Readable.toWeb(res) as ReadableStream<Uint8Array>;
      resolve(new Response(stream, { status: res.statusCode ?? 502, headers: out }));
    });
    active.add(drop);
    up.on("error", (err) => {
      streamErrors++;
      finish();
      resolve(new Response(JSON.stringify({ code: "unavailable", message: `hermeshd: ${err.message}` }), {
        status: 503,
        headers: { ...cors, "content-type": "application/json" },
      }));
    });
    up.on("close", finish);
    req.signal?.addEventListener("abort", onAbort, { once: true });
    up.end(body);
  });
}
