// Node 22.15+/26 synchronous module resolution hook so `node --import ./apps/harmony/scripts/node-loader.mjs --test`
// resolves monorepo workspace packages (@hermesh/*, @bufbuild/protobuf) directly without extra symlinks.
import fs from "node:fs";
import module from "node:module";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import ts from "typescript";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../../..");
const protoPkg = path.join(repoRoot, "packages/proto");
const protobufDir = fs.realpathSync(path.join(protoPkg, "node_modules/@bufbuild/protobuf"));

const exactMap = new Map([
  ["@bufbuild/protobuf", path.join(protobufDir, "dist/esm/index.js")],
  ["@bufbuild/protobuf/wkt", path.join(protobufDir, "dist/esm/wkt/index.js")],
  ["@bufbuild/protobuf/codegenv2", path.join(protobufDir, "dist/esm/codegenv2/index.js")],
  ["@hermesh/her-protocol", path.join(repoRoot, "packages/her-protocol/src/index.ts")],
  ["@hermesh/her-client", path.join(repoRoot, "packages/her-client/src/index.ts")],
  ["@hermesh/her-client/text", path.join(repoRoot, "packages/her-client/src/text.ts")],
]);
for (const m of ["local", "session", "identity", "machine", "screen", "publish", "her"]) {
  exactMap.set(`@hermesh/proto/${m}`, path.join(protoPkg, `src/gen/hermesh/${m}/v1/${m}_pb.ts`));
}

module.registerHooks({
  resolve(specifier, context, nextResolve) {
    const hit = exactMap.get(specifier);
    if (hit) {
      return { url: pathToFileURL(hit).href, shortCircuit: true };
    }
    if (specifier.startsWith("@hermesh/core/")) {
      const sub = specifier.slice("@hermesh/core/".length);
      const target = path.join(repoRoot, "packages/core/src", sub.endsWith(".ts") ? sub : `${sub}.ts`);
      return { url: pathToFileURL(target).href, shortCircuit: true };
    }
    // Support extensionless relative TS imports inside packages/core & packages/proto
    if ((specifier.startsWith("./") || specifier.startsWith("../")) && !path.extname(specifier) && context.parentURL?.startsWith("file:")) {
      const parentDir = path.dirname(fileURLToPath(context.parentURL));
      for (const ext of [".ts", ".js"]) {
        const candidate = path.resolve(parentDir, specifier + ext);
        if (fs.existsSync(candidate)) {
          return { url: pathToFileURL(candidate).href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url.startsWith("file:") && url.endsWith(".ts")) {
      const source = fs.readFileSync(fileURLToPath(url), "utf8");
      const out = ts.transpileModule(source, {
        fileName: fileURLToPath(url),
        compilerOptions: {
          module: ts.ModuleKind.ESNext,
          target: ts.ScriptTarget.ES2023,
        },
      });
      return { format: "module", source: out.outputText, shortCircuit: true };
    }
    return nextLoad(url, context);
  },
});
