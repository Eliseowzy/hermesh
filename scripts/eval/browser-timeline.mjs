// One session per input. Keep page data and tool arguments out of the timing report.
import { createInterface } from "node:readline";

export async function browserTimeline(events) {
  const calls = new Map(), timeline = [];
  let modelMs = null, modelSeq = null;
  const elapsed = (end, start) => Number.isFinite(end - start) ? Math.max(0, end - start) : null;
  for await (const event of events) {
    const e = event.method === "session/event" ? event.params.event : event;
    if (e.type === "message_completed" && e.message.role === "assistant") {
      modelMs = e.message.duration_ms ?? null;
      modelSeq = e.seq;
    }
    if (e.type === "tool_started") {
      const name = e.name === "call_tool" ? e.args?.name : e.name;
      if (name?.startsWith("browser_")) calls.set(e.call_id, { name, seq:e.seq, start:e.ts, modelMs, modelSeq, approvalMs:0 });
    }
    const id = e.call_id ?? e.result?.call_id;
    const call = calls.get(id);
    if (!call) continue;
    if (e.type === "approval_requested") call.requested = e.ts;
    if (e.type === "approval_resolved") call.approvalMs = elapsed(e.ts, call.requested);
    if (e.type === "tool_running") call.running = e.ts;
    if (e.type !== "tool_completed") continue;
    calls.delete(id);
    // Queue includes preflight. Sibling calls share the same model request.
    const beforeRun = elapsed(call.running, call.start);
    const { approvalMs, name, seq } = call;
    const queueMs = beforeRun == null || approvalMs == null ? null : Math.max(0, beforeRun - approvalMs);
    const details = e.result.details;
    const steps = Array.isArray(details?.browser_steps) ? details.browser_steps : [];
    timeline.push({ name, seq, modelSeq:call.modelSeq, modelMs:call.modelMs, approvalMs, queueMs, uncertain:details?.write_uncertain === true,
      steps:steps.map(s => ({ readiness:s?.readiness, write:s?.write, navigationMs:s?.navigation_ms,
        firstContentMs:s?.first_content_ms, verificationMs:s?.verification_ms })) });
  }
  return timeline;
}

if (import.meta.main) {
  async function* events() {
    for await (const line of createInterface({ input:process.stdin })) {
      if (line.trim()) yield JSON.parse(line);
    }
  }
  console.log(JSON.stringify(await browserTimeline(events()), null, 2));
}
