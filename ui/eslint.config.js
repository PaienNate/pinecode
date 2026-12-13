import js from "@eslint/js"
import { defineConfig } from "eslint/config"
import solid from "eslint-plugin-solid"
import globals from "globals"
import tseslint from "typescript-eslint"

// Files the contract chain generates (`pnpm generate`): the heyapi SDK from
// ui/openapi.huma.json and the flat route table. Linting them is noise — the
// authority is api/contract/*.go.
const generated = ["packages/client/src/heyapi/**", "packages/client/src/heyapi-adapter/*.gen.ts"]

export default defineConfig([
  {
    ignores: [
      "**/dist/**",
      "**/node_modules/**",
      "**/.ts-dist/**",
      "**/coverage/**",
      // Vendored Vue build served by the standalone pages; not our source.
      "pages/assets/**",
      ...generated,
    ],
  },

  // Every file: JavaScript correctness rules, non-type-aware TypeScript rules.
  {
    files: ["**/*.{js,mjs,cjs,ts,tsx}"],
    extends: [js.configs.recommended, tseslint.configs.recommended],
    languageOptions: {
      globals: { ...globals.browser, ...globals.node },
    },
    rules: {
      // The codebase uses `_` for intentionally unused bindings (e.g. destructuring rest).
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_", caughtErrors: "none", ignoreRestSiblings: true },
      ],
      // The codebase already writes `import { type X }`; make that the enforced style.
      "@typescript-eslint/consistent-type-imports": ["error", { prefer: "type-imports", fixStyle: "inline-type-imports" }],
      "no-var": "error",
      "prefer-const": ["error", { destructuring: "all" }],
      eqeqeq: ["warn", "always", { null: "ignore" }],
    },
  },

  // Source files owned by a package tsconfig: type-aware rules.
  {
    files: ["packages/*/src/**/*.{ts,tsx}"],
    extends: [tseslint.configs.recommendedTypeChecked],
    languageOptions: {
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
        // The workspace pins TypeScript 6 preview / tsgo builds; the parser still parses them.
        warnOnUnsupportedTypeScriptVersion: false,
      },
    },
    rules: {
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_", caughtErrors: "none", ignoreRestSiblings: true },
      ],
      "@typescript-eslint/consistent-type-imports": ["error", { prefer: "type-imports", fixStyle: "inline-type-imports" }],
      "@typescript-eslint/no-floating-promises": "error",
      "@typescript-eslint/no-misused-promises": ["error", { checksVoidReturn: { attributes: false } }],
      "@typescript-eslint/no-explicit-any": "warn",
      // Real signal, but noisy on methods passed as callbacks — visible without blocking.
      "@typescript-eslint/unbound-method": "warn",
    },
  },

  // Solid components: the reactivity rules catch the mistakes the compiler cannot.
  {
    files: ["**/*.tsx"],
    extends: [solid.configs["flat/typescript"]],
    rules: {
      // Catches real tracking mistakes, but flags many deliberate
      // closure-level reads in this (opencode-derived) codebase — keep it
      // visible without blocking the gate.
      "solid/reactivity": "warn",
      // Its autofix rewrote a ternary return into nested <Show> that does not
      // type-check (TS2769 in composer/spring-height.tsx). Leave the rule off
      // until the fixer can be trusted.
      "solid/components-return-once": "off",
    },
  },

  // Enforce TanStack Solid Query for async data fetching in app & GUI plugins.
  {
    files: [
      "packages/app/src/**/*.{ts,tsx}",
      "packages/gui-plugins/src/**/*.{ts,tsx}",
      "packages/ssh-ui/src/**/*.{ts,tsx}",
    ],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          paths: [
            {
              name: "solid-js",
              importNames: ["createResource"],
              message:
                "Use @tanstack/solid-query (with sdk.*.queryOptions()) for REST/async data fetching; reserve createResource only for intentional local Suspense/non-HTTP boundaries.",
            },
            {
              name: "xstate",
              message:
                "Do not introduce XState: use @tanstack/solid-query for async requests, @kobalte/core for controls, @tanstack/solid-form + zod for complex forms, createSignal/createStore for simple UI flags, and pure-function machine.ts only for genuine multi-phase custom workflows.",
            },
          ],
        },
      ],
    },
  },

  // Tests and the fuzz/fixture helpers may reach for non-null assertions and `any`.
  {
    files: ["**/*.test.{ts,tsx}", "**/test/**/*.{ts,tsx}", "**/test-support/**/*.{ts,tsx}"],
    rules: {
      "@typescript-eslint/require-await": "off",
      "@typescript-eslint/unbound-method": "off",
      "@typescript-eslint/no-non-null-assertion": "off",
      "@typescript-eslint/no-explicit-any": "off",
      "@typescript-eslint/no-unsafe-assignment": "off",
      "@typescript-eslint/no-unsafe-member-access": "off",
      "@typescript-eslint/no-unsafe-argument": "off",
      "@typescript-eslint/no-unsafe-call": "off",
      "@typescript-eslint/no-unsafe-return": "off",
    },
  },

  // Root-level tooling configs (vite, vitest) are plain Node scripts.
  {
    files: ["*.config.{js,mjs,ts}", "vitest.config.ts"],
    languageOptions: { globals: { ...globals.node } },
  },

  // Warning, not a gate: this fires on hand-written legacy shapes ({} record
  // types) — worth reading, but a first pass cannot clean several hundred.
  {
    files: ["**/*.{ts,tsx}"],
    rules: {
      "@typescript-eslint/no-empty-object-type": "warn",
    },
  },
])
