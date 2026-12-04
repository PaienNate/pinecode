# `@opencode/plugin`

The pane and built-in-plugin SDK the web UI is built on:

- `@opencode/plugin/gui` — the GUI plugin API: panes, tabs, commands, settings, appearance.
- `@opencode/plugin/gui/host` — the app's internal window protocol, for workspace imports only.
- `@opencode/plugin/gui/builtin` — the API only the app's built-in plugins use.
- `@opencode/plugin/gui/{main,file,review,browser,updater}` — the per-surface sub-APIs.
- `@opencode/plugin/rpc` — portable RPC contract definitions.
- `@opencode/plugin/host`, `/runtime` — the plugin loader the server used; kept while the
  remaining entrypoints reference it.

This package used to carry the server and terminal plugin SDKs as well. They are gone:
this repository ships a web UI and nothing loads a server or TUI plugin, so the only
authoring surface left is the GUI one.
