// Drive the same synthetic pages as workflow_matrix through an installed agent-browser.
import { execFile } from "node:child_process";
import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { promisify } from "node:util";

const html = await readFile(new URL("../crates/her-browser/tests/workflows.html", import.meta.url));
const server = createServer((req, res) => {
  res.writeHead(200, {"Content-Type": "text/html; charset=utf-8"});
  res.end(html);
});
await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
const address = "http://127.0.0.1:" + server.address().port;
const run = promisify(execFile);
const session = "her-reference-" + process.pid;
async function command(...args) {
  const result = await run(process.argv.slice(2).find(arg => arg !== "--refs") || "agent-browser", ["--session",session,"--no-auto-connect", ...args], { timeout: 20000 });
  return result.stdout.trim();
}
// Optional comparison with the same locator source as Hermesh. Keep the original
// CSS baseline available to distinguish locator work from action latency.
const refs = process.argv.includes("--refs");
let replacementClicks = 0;
function ref(snapshot, label) {
  const lines = snapshot.split("\n").filter(line =>
    /(?:button|textbox|checkbox) "/.test(line) && line.includes(label) && line.includes("ref="));
  if (lines.length !== 1) throw new Error("Expected one control for " + label);
  return "@" + lines[0].match(/ref=(e\d+)/)[1];
}
const cases = {search:30, cart:35, office:30, draft:25, issues:25, sheet:25, form:35, recovery:25};
async function workflow(kind,i) {
  await command("open", address + "/workflows?" + kind + "-" + i);
  const page = refs ? await command("snapshot") : "";
  const value = "Topic " + i;
  let expected = value;
  if (["cart","issues","sheet"].includes(kind)) {
    const row = kind === "sheet" ? "tr" : "li";
    await command("click", refs ? ref(page, "Record [" + i + "]") : row + ":nth-child(" + (i+1) + ") button");
    expected = kind === "sheet" ? "Row " + i : kind + i + "/" + (kind === "cart" ? 34 : 35);
  } else if (kind === "recovery") {
    // A click on Continue can hit its replacement. Never click Resume again in that case.
    if (refs) {
      const original = ref(page, '"Continue"');
      let rejected = false;
      try {
        await command("click", original);
      } catch (err) {
        if (err.killed || !err.code) throw err;
        rejected = true;
      }
      const title = await command("get", "title");
      if (title === "Recovered " + i) replacementClicks++;
      if (!rejected || title !== "Pending") return false;
      await command("click", ref(await command("snapshot"), '"Resume ' + i + '"'));
    } else {
      await command("hover", "button");
      await command("find", "text", "Resume " + i, "click");
    }
    expected = "Recovered " + i;
  } else {
    const [field,action] = {search:["Search","Read"], office:["Filename","Rename"], draft:["Subject","Save draft"], form:["Code","Submit"]}[kind];
    if (kind === "form") await command("check", refs ? ref(page, '"Agree"') : "input[type=checkbox]");
    await command("fill", refs ? ref(page, '"' + field + '"') : '[aria-label="' + field + '"]', value);
    if (refs) await command("click", ref(page, '"' + action + '"'));
    else await command("find","text",action,"click");
    if (kind === "office") await command("click", refs ? ref(await command("snapshot"), '"Confirm"') : "dialog button");
  }
  return await command("get","title") === expected;
}
try {
  await command("open",address);
  for (const [kind,count] of Object.entries(cases)) {
    const times = [];
    let passed = 0;
    for (let i=0;i<count;i++) {
      const start = performance.now();
      try {
        if (await workflow(kind,i)) passed++;
      } catch (error) {
        console.error(kind,i,error.message);
        if (error.killed) throw error;
      }
      times.push(Math.round(performance.now()-start));
    }
    times.sort((a,b)=>a-b);
    console.log(JSON.stringify({kind,passed,total:count,...(refs && kind === "recovery" ? {replacementClicks} : {}),p50_ms:times[Math.floor(count/2)],p95_ms:times[Math.ceil(count*0.95)-1]}));
    if (passed !== count) process.exitCode = 1;
  }
} finally {
  server.close();
  await command("close");
}
