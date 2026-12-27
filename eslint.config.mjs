// Checks that fail the build. A rule joins only after it has caught a real
// mistake from this repository's history, shown by running it on that commit.
// Rules with many existing findings start frozen: eslint-suppressions.json lists
// those, new ones fail, and the list may only shrink (`pnpm lint:prune` after a fix).
import comments from "@eslint-community/eslint-plugin-eslint-comments";
import reactHooks from "eslint-plugin-react-hooks";
import tseslint from "typescript-eslint";
import { hermeshPlugin } from "./scripts/ci/eslint-hermesh-plugin.mjs";

export default [
  {
    ignores: [
      "**/node_modules/**",
      ".claude/**",
      "**/target/**",
      "**/.build/**",
      "apps/ios/build/**",
      "apps/ios/DerivedData/**",
      "apps/android/build/**",
      "apps/android/**/build/**",
      "apps/harmony/build/**",
      "apps/harmony/.native-cache/**",
      "apps/harmony/**/build/**",
      "apps/harmony/.hvigor/**",
      "apps/harmony/**/oh_modules/**",
      "apps/harmony/**/hvigorfile.ts",
      "apps/harmony/entry/src/main/cpp/types/**",
      "apps/harmony/entry/src/main/ets/gen/**",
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
    plugins: {
      "react-hooks": reactHooks,
      "@typescript-eslint": tseslint.plugin,
      "eslint-comments": comments,
      hermesh: hermeshPlugin,
    },
    // An exemption that exempts nothing is an error: it would hide a later mistake on that line.
    linterOptions: { reportUnusedDisableDirectives: "error" },
    rules: {
      // A hook after an early return changed the hook count between the session
      // and New pages, and React unmounted the window (#154).
      "react-hooks/rules-of-hooks": "error",
      // Frozen, not yet proven by a bug here: the code already marks the dependencies it leaves out on purpose.
      "react-hooks/exhaustive-deps": "error",
      // A promise nobody awaits loses its error: the failure is never shown or logged.
      "@typescript-eslint/no-floating-promises": [
        "error",
        { allowForKnownSafeCalls: [{ from: "package", package: "node:test", name: ["test", "describe", "it", "suite"] }] },
      ],
      // An async function where a plain callback is expected: what it throws is lost.
      "@typescript-eslint/no-misused-promises": "error",
      // A value added to a union or enum (a proto enum included) and a switch left without a case for it.
      "@typescript-eslint/switch-exhaustiveness-check": "error",
      // `as any` or bare `@ts-ignore` silently blinds no-floating-promises and switch-exhaustiveness-check.
      "@typescript-eslint/no-explicit-any": "error",
      "@typescript-eslint/ban-ts-comment": ["error", { "ts-expect-error": "allow-with-description", "ts-ignore": true, "ts-nocheck": true }],
      // Empty `catch {}` hides thrown failures without stating why.
      "no-empty": ["error", { allowEmptyCatch: false }],
      // A rule turned off in place says why: `// eslint-disable-next-line rule -- reason`.
      "eslint-comments/require-description": "error",
    },
  },
  {
    files: ["**/*.{ts,tsx}"],
    ignores: ["apps/desktop/e2e/**", "**/*.test.{ts,tsx}", "**/*.spec.{ts,tsx}"],
    rules: {
      // Empty `.catch(() => {})` on RPC/UI promises causes dead buttons with no feedback.
      "hermesh/no-silent-promise-catch": "error",
    },
  },
  {
    files: ["apps/desktop/src/renderer/src/**/*.{ts,tsx}"],
    ignores: ["**/*.test.{ts,tsx}"],
    rules: {
      // Synchronous window.close() inside click/key handlers races window teardown (36660b40).
      "hermesh/no-sync-window-close": "error",
      // Uncleaned DOM listeners, intervals, and observers leave ghost UI state on unmount.
      "hermesh/require-effect-cleanup": "error",
    },
  },
  {
    files: ["apps/desktop/src/renderer/src/**/*.tsx", "her/apps/console/src/**/*.tsx"],
    ignores: ["**/*.test.{ts,tsx}", "apps/desktop/src/renderer/src/AgentCluster.tsx"],
    rules: {
      // Hardcoded English JSX aria-label/title/placeholder bypasses locales.test.ts.
      "hermesh/no-unlocalized-jsx-attr": "error",
      // Inline #hex / rgb() / white / black breaks dark & light mode contrast parity.
      "hermesh/no-hardcoded-theme-color": "error",
    },
  },
];
