// Checks that fail the build. A rule joins only after it has caught a real
// mistake from this repository's history, shown by running it on that commit.
// Rules with many existing findings start frozen: eslint-suppressions.json lists
// those, new ones fail, and the list may only shrink (`pnpm lint:prune` after a fix).
import comments from "@eslint-community/eslint-plugin-eslint-comments";
import reactHooks from "eslint-plugin-react-hooks";
import tseslint from "typescript-eslint";

export default [
  {
    ignores: [
      "**/node_modules/**",
      "**/out/**",
      "**/dist/**",
      "**/test-results/**",
      "**/playwright-report/**",
      "apps/desktop/perf/results/**",
      "packages/proto/src/gen/**",
      // In no tsconfig, so not type-checked either.
      "packages/core/vitest.config.ts",
      "her/apps/chrome-extension/**",
    ],
  },
  {
    files: ["**/*.{ts,tsx}"],
    languageOptions: {
      parser: tseslint.parser,
      // Each file is read with the types of the tsconfig nearest it; the one test
      // its package's tsconfig leaves out is read with the shared options.
      parserOptions: {
        projectService: { allowDefaultProject: ["packages/ui/src/*.test.ts"], defaultProject: "tsconfig.base.json" },
        tsconfigRootDir: import.meta.dirname,
      },
    },
    plugins: { "react-hooks": reactHooks, "@typescript-eslint": tseslint.plugin, "eslint-comments": comments },
    // An exemption that exempts nothing is an error: it would hide a later mistake on that line.
    linterOptions: { reportUnusedDisableDirectives: "error" },
    rules: {
      // A hook after an early return changed the hook count between the session
      // and New pages, and React unmounted the window (#154).
      "react-hooks/rules-of-hooks": "error",
      // Frozen, not yet proven by a bug here: the code already marks the dependencies it leaves out on purpose.
      "react-hooks/exhaustive-deps": "error",
      // A promise nobody awaits loses its error: the failure is never shown or logged.
      "@typescript-eslint/no-floating-promises": ["error", { allowForKnownSafeCalls: [{ from: "package", package: "node:test", name: ["test", "describe", "it", "suite"] }] }],
      // An async function where a plain callback is expected: what it throws is lost.
      "@typescript-eslint/no-misused-promises": "error",
      // A value added to a union or enum (a proto enum included) and a switch left without a case for it.
      "@typescript-eslint/switch-exhaustiveness-check": "error",
      // A rule turned off in place says why: `// eslint-disable-next-line rule -- reason`.
      "eslint-comments/require-description": "error",
    },
  },
];
