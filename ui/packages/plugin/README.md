# `@opencode/plugin`

The pane and built-in-plugin SDK the web UI is built on:

- `@opencode/plugin/gui` — the GUI plugin API: panes, tabs, commands, settings, appearance.
- `@opencode/plugin/gui/host` — the app's internal window protocol, for workspace imports only.
- `@opencode/plugin/gui/builtin` — the API only the app's built-in plugins use.
- `@opencode/plugin/gui/{main,file,review,browser,updater}` — the per-surface sub-APIs.
- `@opencode/plugin/rpc` — portable RPC contract definitions.

This package is private to the Web UI workspace. The app uses the GUI contracts directly from source; no SDK is published. The old server/TUI authoring and runtime-loader entrypoints are not part of the Web UI.
