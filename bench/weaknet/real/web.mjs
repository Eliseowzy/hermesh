// node web.mjs <debugging port> <file with the start> <file for the marks>: a browser of its own, two public pages.
import fs from "node:fs";
const [port, , marks] = process.argv.slice(2), base = `http://127.0.0.1:${port}`;
const pages = ["https://zh.wikipedia.org/wiki/北京故宫", "https://developer.mozilla.org/zh-CN/docs/Web/CSS/Guides/Flexible_box_layout/Basic_concepts"];
async function connect(t) {
  const ws = new WebSocket(t.webSocketDebuggerUrl), wait = new Map(); let n = 0;
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = (e) => { const m = JSON.parse(e.data); wait.get(m.id)?.(m.result ?? m); };
  return { id: t.id, send: (method, params = {}) => new Promise((r) => { wait.set(++n, r); ws.send(JSON.stringify({ id: n, method, params })); }) };
}
const tabs = (await (await fetch(`${base}/json`)).json()).filter((t) => t.type === "page");
while (tabs.length < 2) tabs.push(await (await fetch(`${base}/json/new?about:blank`, { method: "PUT" })).json());
const [one, two] = await Promise.all(tabs.slice(0, 2).map(connect));
const { windowId } = await one.send("Browser.getWindowForTarget");
await one.send("Browser.setWindowBounds", { windowId, bounds: { left: 0, top: 40, width: 1300, height: 880 } });
for (const t of [one, two]) await t.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "reduce" }] });
await Promise.all([one.send("Page.navigate", { url: pages[0] }), two.send("Page.navigate", { url: pages[1] })]);
await new Promise((r) => setTimeout(r, 9000));
await one.send("Page.bringToFront");
const js = async (c, e) => (await c.send("Runtime.evaluate", { expression: e, returnByValue: true })).result?.value;
console.log("pages:", await js(one, "document.title"), "|", await js(two, "document.title"));
const box = await js(one, `(()=>{const i=[...document.querySelectorAll('input[name=search]')].find(i=>i.offsetWidth);i.focus();const r=i.getBoundingClientRect();return [screenX+r.x,screenY+outerHeight-innerHeight+r.y,r.width,r.height]})()`);
await new Promise((r) => setTimeout(r, 1500));
const t0 = Date.now() / 1000 + 2; fs.writeFileSync(process.argv[3], String(t0));
const at = (t) => new Promise((r) => setTimeout(r, Math.max(0, (t0 + t) * 1000 - Date.now())));
const mark = (name, more = {}) => fs.appendFileSync(marks, JSON.stringify({ name, at: Date.now() / 1000, ...more }) + "\n");
await at(0); mark("open");
for (const [i, c] of [..."remote desktop"].entries()) { await at(4 + i * 0.15); mark(c === " " ? "space" : "key", { box }); one.send("Input.insertText", { text: c }); }
await at(8.5); mark("search gone"); await js(one, "document.activeElement.value='';document.activeElement.blur()");
await at(10); mark("moving");
for (let i = 1; i <= 150; i++) { await at(10 + i / 60); one.send("Input.dispatchMouseEvent", { type: "mouseWheel", x: 500, y: 500, deltaX: 0, deltaY: 12 }); }
mark("scrolled");
await at(15); mark("tab"); await two.send("Page.bringToFront");
await at(19); mark("tab back"); await one.send("Page.bringToFront");
await at(23); mark("end");
await new Promise((r) => setTimeout(r, 500)); process.exit(0);
