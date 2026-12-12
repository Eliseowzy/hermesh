// Reads a NETLAB log of the QUIC experiment and reports, per kind of switch and per
// strategy, how often the connection was lost and how long the echo stream stalled.
import { readFileSync } from "node:fs";
const ev = [];
for (const line of readFileSync(process.argv[2], "utf8").split("\n")) {
  const m = line.match(/^\s*(\d+\.\d+)\s+\d+\s+\d+ I NETLAB\s*: (DRV|CB|EV) (.*)$/);
  if (m) ev.push({ t: Number(m[1]) * 1000, kind: m[2], text: m[3] });
}
const workers = [...new Set(ev.filter((e) => e.kind === "EV" && e.text.startsWith("q_")).map((e) => e.text.split(" ")[0]))].sort();
const out = {};
// A stall is reported when it ends, and a connection that went silent is closed 15 s later:
// both belong to the switch during which the silence began.
for (const e of ev) {
  const gap = e.text.match(/ gap ms=(\d+)/);
  if (gap) e.t -= Number(gap[1]) - 300; // the last echo came up to 200 ms before the switch
  else if (/ down .*no recent network activity/.test(e.text)) e.t -= 14700;
}
ev.sort((a, b) => a.t - b.t);
const drv = ev.map((e, i) => ({ ...e, i })).filter((e) => e.kind === "DRV");
for (let d = 0; d < drv.length - 1; d++) {
  const scenario = drv[d].text.split(" ")[0], win = ev.slice(drv[d].i + 1, drv[d + 1].i);
  for (const w of workers) {
    const mine = win.filter((e) => e.kind === "EV" && e.text.startsWith(w + " "));
    const s = ((out[scenario] ??= {})[w] ??= { n: 0, lost: 0, migrated: 0, migrateFail: 0, stall: [], noConn: 0 });
    s.n++;
    if (mine.some((e) => e.text.includes(" down "))) s.lost++;
    if (mine.some((e) => e.text.includes(" migrated "))) s.migrated++;
    if (mine.some((e) => e.text.includes(" migrate_fail "))) s.migrateFail++;
    s.stall.push(Math.max(0, ...mine.filter((e) => e.text.includes(" gap ")).map((e) => Number(e.text.match(/ms=(\d+)/)[1]))));
  }
}
const q = (a, p) => { const s = [...a].sort((x, y) => x - y); return s[Math.min(s.length - 1, Math.floor(p * s.length))]; };
for (const [scenario, by] of Object.entries(out)) {
  console.log(`\n== ${scenario}`);
  for (const [w, s] of Object.entries(by)) console.log(`  ${w.padEnd(14)} switches=${s.n}  connection lost in ${s.lost}  migrated in ${s.migrated}  migration failed in ${s.migrateFail}  longest stall: median=${q(s.stall, 0.5)} ms p95=${q(s.stall, 0.95)} ms max=${Math.max(...s.stall)} ms (0 = under 500 ms)`);
}
