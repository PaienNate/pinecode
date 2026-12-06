# Web UI: remove the Bun requirement

PineCode ships the Go backend and Vite Web UI, not independent npm SDKs. Keep the app, GUI plugin host, built-ins, client and their working workspace interfaces. Do not change product behavior or drop test coverage. Bun examples in historical records, file icons, and transcript rendering are not runtime dependencies.

Keeping Bun just for tests leaves contributors dependent on two runtimes. Rewriting all tests for `node:test` would also change JSX, mocking, and matcher semantics. Use Node 24/pnpm and Vitest with Vite's Solid transform and explicit per-package environments instead; use Node's standard library for local tools.

## Tasks

### Task 1: Remove standalone release paths and dead server loader

Make the Web UI workspace packages private and remove package-only publishing hooks. Audit old server plugin and runtime import consumers separately from `@opencode/plugin/gui/host`. The Web product must still build; production source must no longer reference removed entrypoints. Run `cd ui && pnpm build` without Bun on PATH.

### Task 2: Move the frontend tests to Node

Preserve test files, assertions, time control, DOM and conditional Solid resolution, subprocess semantics and import-boundary assertions. Run every frontend test via `cd ui && pnpm test` without Bun and compare with the baseline.

### Task 3: Remove Bun from supported maintenance commands

Use Node for generation/fuzz scripts and TypeScript for type checking; remove Bun test runners, package dependencies and configuration only after replacing their uses. Document the supported commands in `ui/README.md` and `AGENTS.md`.

### Task 4: Prove the supported workflow

With no Bun installed or callable, verify `pnpm install --frozen-lockfile`, `pnpm generate`, `pnpm typecheck`, `pnpm test`, and `pnpm build` in `ui`. Run Go regressions and smoke-check the Web UI. Report pre-existing failures separately, if any.

## Review Focus

Browser-vs-SSR Solid entrypoint selection, fake clock vs process timers, HTTP and child process teardown, Vite `?raw`/workspace imports, and whether selected exports are needed by the Web host rather than the abandoned server loader.

## Verification evidence

- On Node 24.14.0 and pnpm 10.27.0 without Bun on PATH, an isolated copy of the source (including the newly unignored Web assets) passed frozen installation, the icon-usage freshness check and the production build.
- Contract generation succeeded with 143 routes and left no tracked output changes. The icon-name, spinner, Tailwind, theme and config schema generators and the differential fuzz smoke test ran without Bun.
- Go full regression passed; `/api/info` returned HTTP 200 and Chromium mounted the Web UI with no uncaught exceptions.
- The pre-migration app type check reported 125 diagnostics. The migrated app type check reported 115, with no new diagnostic after normalizing file locations.
- The original Bun baseline already failed in `app` (35), `client` (34), `gui-plugins` (1), `session-ui` (10) and `ui` (1, missing a generator dependency). Existing test assertions and snapshot values remain in the migrated suites.
- The default `pnpm test` finished with exit 1: 534 files, 5,388 passing tests and 80 failing tests. All 80 failing titles match the original Bun baseline; there were no unhandled rejections or worker errors. The full-green test and typecheck gates remain open because of baseline failures.
