// Bundle the unreleased facade with exactly the Git dependencies used by the Host.
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { readFileSync, readdirSync, mkdirSync, writeFileSync, rmSync } from "node:fs";
import { dirname, resolve } from "node:path";

const root = resolve(process.argv[2]);
const out = resolve(import.meta.dirname, "../third_party/betteroffice");
const read = file => readFileSync(file, "utf8");
const rev = execFileSync("git", ["rev-parse", "HEAD"], { cwd: root, encoding: "utf8" }).trim();
const host = read(resolve(import.meta.dirname, "../her/Cargo.toml"));
const pins = host.split("\n").filter(line => line.includes('git = "https://github.com/Eliseowzy/betteroffice"'));
const manifest = JSON.parse(read(resolve(out, "manifest.json")));
if (!pins.length || !pins.every(line => line.includes(rev)) || manifest.commit !== rev) throw Error("Host and desktop BetterOffice revisions differ");
const workspace = read(resolve(root, "Cargo.toml"));
const git = `git = "https://github.com/Eliseowzy/betteroffice", rev = "${rev}"`;
for (const format of ["xlsx", "docx"]) {
  const source = resolve(root, "crates/betteroffice-" + format);
  const cargo = read(resolve(source, "Cargo.toml")).split("[dev-dependencies]")[0]
    .replace(/^(version|edition|homepage|repository|license)\.workspace = true$/gm, (_, name) => workspace.split("\n").find(line => line.startsWith(name + " = ")))
    .replace(/^([a-z-]+)(?:\.workspace = true| = \{ workspace = true(.*?) \})$/gm, (_, name, options = "") => {
      const dep = workspace.split("\n").find(line => line.startsWith(name + " = { path") || line.startsWith(name + " = { package"));
      if (!dep) throw Error("Unknown workspace dependency " + name);
      return dep.replace(/path = "[^"]+", version = "[^"]+"/, git + options);
    }).trimEnd() + "\n";
  const hash = createHash("sha256");
  const target = resolve(out, "betteroffice-" + format);
  function write(name, bytes) {
    const file = resolve(target, name);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, bytes);
    hash.update(name).update("\0").update(createHash("sha256").update(bytes).digest());
  }
  rmSync(resolve(target, "src"), { recursive: true, force: true });
  write("Cargo.toml", cargo);
  write("README.md", readFileSync(resolve(source, "README.md")));
  for (const entry of readdirSync(resolve(source, "src"), { recursive: true, withFileTypes: true }).filter(e => e.isFile()).map(e => resolve(e.parentPath, e.name)).sort()) {
    const name = entry.slice(source.length + 1).replaceAll("\\", "/");
    write(name, readFileSync(entry));
  }
  manifest[format + "NativeSha256"] = hash.digest("hex");
}
writeFileSync(resolve(out, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
