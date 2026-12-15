// Run after bun run build:packages in the BetterOffice checkout.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

const cwd = resolve(process.argv[2]);
const out = resolve(import.meta.dirname, "../third_party/betteroffice");
mkdirSync(out, { recursive: true });
const lockfile = resolve(out, "../../pnpm-lock.yaml");
let lock = readFileSync(lockfile, "utf8");
const git = (...args) => execFileSync("git", args, { cwd, encoding: "utf8" }).trim();
const manifest = { commit: git("rev-parse", "HEAD"), dirty: Boolean(git("status", "--porcelain")), packages: {} };
copyFileSync(resolve(cwd, "LICENSE"), resolve(out, "LICENSE"));
for (const name of ["fonts-cjk", "fonts-latin", "fonts", ...["docx", "pptx", "xlsx"].flatMap(f => [f, f+"-i18n", f+"-react"])]) {
  const dir = resolve(cwd, "packages", name);
  const { version } = JSON.parse(readFileSync(resolve(dir, "package.json"), "utf8"));
  const archive = resolve(out, name + ".tgz");
  execFileSync("bun", ["pm", "pack", "--ignore-scripts", "--destination", out], { cwd: dir });
  renameSync(resolve(out, "betteroffice-" + name + "-" + version + ".tgz"), archive);
  const bytes = readFileSync(archive);
  manifest.packages[name] = { version, sha256: createHash("sha256").update(bytes).digest("hex") };
  // pnpm reuses the previous integrity for a tarball with an unchanged file path.
  const tarball = "tarball: file:third_party/betteroffice/" + name + ".tgz";
  const line = lock.split("\n").find(line => line.includes(tarball));
  if (!line?.includes("integrity: sha512-")) throw new Error("Missing lock entry for " + name);
  lock = lock.replace(line, line.replace(/sha512-[^,]+/, "sha512-" + createHash("sha512").update(bytes).digest("base64")));
}
writeFileSync(resolve(out, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
writeFileSync(lockfile, lock);
await import("./pack-office-native.mjs");
