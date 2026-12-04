# Plugin Package Guide

- This repository ships a web UI, so `src/gui/` is the only SDK left. The server (Promise and
  Effect) and TUI authoring APIs were removed along with their entrypoints.
- `src/gui/` is the pane SDK the app and its built-in plugins are written against. A domain
  adds only the functions that make sense in the window.
- The GUI SDK never loads in a server process, so `runtime-modules.ts` skips `gui/`.
- `src/gui/` follows `packages/gui-plugins/AGENTS.md`: the built-ins there are its main users, and `bun run lint` from the repository root checks its TSDoc (`script/sdk-docs.ts`). Run `bun run generate` here after the app's icon catalog changes.
- `src/gui/host.ts` (`@opencode/plugin/gui/host`) is the app's and desktop's internal protocol, for workspace imports only: `tsconfig.build.json` leaves it out of `dist` and `script/pack.ts` exports it as `null`. Keep public SDK modules from importing it.
- `src/gui/builtin.ts` (`@opencode/plugin/gui/builtin`, the API only the app's built-in plugins use) and `src/gui/updater.ts` (`@opencode/plugin/gui/updater`, the app's own updater contract) are workspace-only the same way, and neither is a module a plugin bundle may require. `src/gui/internal.ts` holds the window host's internals the public helpers read; `gui/host` re-exports them. The `./gui/*` export is `null`, so only the listed `gui` subpaths resolve.
