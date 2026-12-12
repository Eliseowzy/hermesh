// Reads a NETLAB log (logcat -v epoch) and reports, per kind of switch and per way of
// recovering, how long each relay connection was down.
import { readFileSync } from "node:fs";
const ev = [];
for (const line of readFileSync(process.argv[2], "utf8").split("\n")) {
  const m = line.match(/^\s*(\d+\.\d+)\s+\d+\s+\d+ I NETLAB\s*: (DRV|CB|EV) (.*)$/);
  if (m) ev.push({ t: Number(m[1]) * 1000, kind: m[2], text: m[3] });
}
const workers = ["watchdog", "callback", "bound"];
const stats = {};
const add = (scenario, worker, metric, v) => { if (v !== undefined && !Number.isNaN(v)) ((stats[scenario] ??= {})[metric] ??= {})[worker] = [...(stats[scenario][metric][worker] ?? []), v]; };
const drv = ev.map((e, i) => ({ ...e, i })).filter((e) => e.kind === "DRV");
for (let d = 0; d < drv.length - 1; d++) {
  const scenario = drv[d].text.split(" ")[0], t0 = drv[d].t, win = ev.slice(drv[d].i + 1, drv[d + 1].i);
  const avail = win.find((e) => e.kind === "CB" && e.text.startsWith("available"))?.t;
  add(scenario, "system", "the system reports the new default network, from the command", avail - t0);
  for (const w of workers) {
    const mine = win.filter((e) => e.kind === "EV" && e.text.startsWith(w + " "));
    const down = mine.find((e) => / down /.test(" " + e.text.slice(w.length)));
    const upAfter = (t, wifi) => mine.find((e) => e.t >= t && e.text.includes(" up ") && (!wifi || e.text.includes("src=10.0.2.16")));
    if (scenario === "wifi_off") {
      const up = down && upAfter(down.t);
      add(scenario, w, "connection seen closed, from the command", down?.t - t0);
      add(scenario, w, "connected again, from the command", up?.t - t0);
      add(scenario, w, "time without a connection", up?.t - down?.t);
    } else if (scenario === "wifi_on") {
      const up = upAfter(t0, true);
      const lastDown = up && [...mine].reverse().find((e) => e.t <= up.t && e.text.includes(" down "));
      add(scenario, w, "connected over Wi-Fi, from when the system reported Wi-Fi", up?.t - avail);
      add(scenario, w, "time without a connection", up?.t - lastDown?.t);
      if (!up) add(scenario, w, "never moved to Wi-Fi within the window (count)", 1);
    } else if (scenario === "airplane_on") {
      add(scenario, w, "connection seen closed, from the command", down?.t - t0);
    } else if (scenario === "airplane_off") {
      const up = upAfter(t0);
      add(scenario, w, "connected again, from when the system reported a network", up?.t - avail);
      if (!up) add(scenario, w, "not connected within the window (count)", 1);
    }
  }
}
const q = (a, p) => { const s = [...a].sort((x, y) => x - y); return s[Math.min(s.length - 1, Math.floor(p * s.length))]; };
for (const [scenario, metrics] of Object.entries(stats)) {
  console.log(`\n== ${scenario}`);
  for (const [metric, by] of Object.entries(metrics)) {
    console.log(`  ${metric}`);
    for (const [w, a] of Object.entries(by)) console.log(`    ${w.padEnd(9)} n=${String(a.length).padStart(2)}  median=${Math.round(q(a, 0.5))} ms  p95=${Math.round(q(a, 0.95))} ms  min=${Math.round(Math.min(...a))}  max=${Math.round(Math.max(...a))}`);
  }
}
const count = (re) => ev.filter((e) => re.test(e.text)).length;
console.log(`\nbind failures: ${count(/bind_fail/)}   failed dials: watchdog ${count(/^watchdog dial_fail/)}, callback ${count(/^callback dial_fail/)}, bound ${count(/^bound dial_fail/)}`);
