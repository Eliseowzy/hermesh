// Validate the vendored SDK without requiring a BetterOffice checkout.
import { createHash } from "node:crypto";
import { readFileSync, readdirSync } from "node:fs";
import { resolve } from "node:path";
import assert from "node:assert/strict";

const root = resolve(import.meta.dirname, "..");
const sdk = resolve(root, "third_party/betteroffice");
const read = file => readFileSync(file, "utf8");
const manifest = JSON.parse(read(resolve(sdk, "manifest.json")));
const sha256 = bytes => createHash("sha256").update(bytes).digest();
assert.match(manifest.commit, /^[a-f0-9]{40}$/);
const lock = read(resolve(root, "her/Cargo.lock"));
const sources = lock.split("\n").filter(s => s.includes("git+https://github.com/Eliseowzy/betteroffice?"));
assert(sources.length && sources.every(s => s.endsWith(`?rev=${manifest.commit}#${manifest.commit}"`)), "Rust engine differs from desktop");
for (const format of ["word", "slide"]) {
  assert(read(resolve(root, `her/crates/her-${format}/src/lib.rs`)).includes(`"betteroffice ${manifest.commit.slice(0, 9)}"`), "Wrong replica engine: " + format);
}
for (const format of ["xlsx", "docx"]) {
  const dir = resolve(sdk, "betteroffice-" + format);
  const src = readdirSync(resolve(dir, "src"), { recursive: true, withFileTypes: true })
    .filter(e => e.isFile()).map(e => resolve(e.parentPath, e.name).slice(dir.length + 1).replaceAll("\\", "/")).sort();
  const hash = createHash("sha256");
  for (const name of ["Cargo.toml", "README.md", ...src]) {
    hash.update(name).update("\0").update(sha256(readFileSync(resolve(dir, name))));
  }
  assert.equal(hash.digest("hex"), manifest[format + "NativeSha256"], "Native sources changed: " + format);
}
const archives = readdirSync(sdk).filter(name => name.endsWith(".tgz")).sort();
assert.deepEqual(archives, Object.keys(manifest.packages).map(name => name + ".tgz").sort());
for (const [name, info] of Object.entries(manifest.packages)) {
  assert.equal(sha256(readFileSync(resolve(sdk, name + ".tgz"))).toString("hex"), info.sha256, "SDK archive changed: " + name);
}
console.log(`Office SDK ${manifest.commit} verified${manifest.dirty ? " (includes workspace changes)" : ""}`);
