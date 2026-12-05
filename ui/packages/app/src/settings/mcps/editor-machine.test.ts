import { expect, test } from "bun:test"
import type { McpServerDetail } from "@opencode/client/promise"
import { blankDraft, MCP_REDACTED, type McpEditorDraft, type McpEditorTarget, type McpScope } from "./editor"
import {
  INITIAL_MCP_EDITOR_STATE,
  selectMcpEditorCanClose,
  selectMcpEditorCanSave,
  selectMcpEditorConflict,
  selectMcpEditorDraft,
  selectMcpEditorIssues,
  selectMcpEditorMessage,
  selectMcpEditorTools,
  transitionMcpEditor,
  type McpEditorEffect,
  type McpEditorEvent,
  type McpEditorState,
} from "./editor-machine"

function replay(events: McpEditorEvent[], state: McpEditorState = INITIAL_MCP_EDITOR_STATE) {
  return events.reduce<{ state: McpEditorState; effects: McpEditorEffect[] }>(
    (current, event) => {
      const result = transitionMcpEditor(current.state, event)

      return { state: result.state, effects: [...current.effects, ...result.effects] }
    },
    { state, effects: [] },
  )
}

/** A draft whose entry is the given JSON value, written as the editor writes it. */
const entry = (scope: McpScope, name: string, value: unknown): McpEditorDraft => ({
  ...blankDraft(scope),
  name,
  json: JSON.stringify(value, null, 2),
})

const EDIT: McpEditorTarget = { kind: "edit", name: "github" }
const NEW: McpEditorTarget = { kind: "new", scope: "project" }

function detail(overrides: Partial<McpServerDetail> = {}): McpServerDetail {
  return {
    args: ["-y", "@modelcontextprotocol/server-github"],
    command: "npx",
    disabled: false,
    disabledTools: [],
    environment: { GITHUB_TOKEN: MCP_REDACTED },
    fingerprint: "sha256:one",
    headers: {},
    name: "github",
    scope: "project",
    status: { status: "connected" },
    tools: [
      { name: "search", enabled: true, description: "Search code" },
      { name: "delete", enabled: false },
    ],
    transport: "stdio",
    url: "",
    ...overrides,
  }
}

/** An edit target that has finished reading. */
const LOADED = replay([
  { type: "opened", target: EDIT },
  { type: "load.succeeded", attempt: 1, detail: detail() },
]).state

test("a new declaration is ready without reading anything", () => {
  const opened = replay([{ type: "opened", target: NEW }])

  expect(opened.state.status).toBe("ready")
  expect(opened.effects).toEqual([])
  expect(selectMcpEditorDraft(opened.state)).toEqual(blankDraft("project"))
})

test("an existing declaration reads once, and its draft keeps the redaction marker", () => {
  const opened = replay([{ type: "opened", target: EDIT }])

  expect(opened.effects).toEqual([{ type: "load", attempt: 1, server: "github" }])

  const ready = transitionMcpEditor(opened.state, { type: "load.succeeded", attempt: 1, detail: detail() })

  expect(ready.state.status).toBe("ready")
  expect(selectMcpEditorTools(ready.state).map((tool) => tool.name)).toEqual(["search", "delete"])
  // The server reported one tool disabled without listing it, and the entry carries it either way.
  expect(JSON.parse(selectMcpEditorDraft(ready.state)?.json ?? "{}").disabledTools).toEqual(["delete"])
})

test("a save is refused while the declaration is loading", () => {
  const loading = replay([{ type: "opened", target: EDIT }])

  const attempted = transitionMcpEditor(loading.state, { type: "save.requested" })

  expect(attempted.state).toBe(loading.state)
  expect(attempted.effects).toEqual([])
  expect(selectMcpEditorCanSave(loading.state)).toBe(false)
})

test("a save is refused while one is already saving", () => {
  const dirty: McpEditorDraft = entry("project", "mine", { command: "npx" })
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: dirty },
  ])
  const saving = replay([{ type: "save.requested" }], ready.state)

  const again = transitionMcpEditor(saving.state, { type: "save.requested" })

  expect(saving.effects.map((effect) => effect.type)).toEqual(["save"])
  expect(again.state).toBe(saving.state)
  expect(again.effects).toEqual([])
  expect(selectMcpEditorCanSave(saving.state)).toBe(false)
})

test("a save sends every field, with the stored value handed back as the marker", () => {
  const edited = entry("project", "github", {
    type: "stdio",
    command: "npx",
    args: ["-y", "server-github"],
    env: { GITHUB_TOKEN: MCP_REDACTED },
    disabled: true,
  })
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: edited },
  ])
  const saving = replay([{ type: "save.requested" }], ready.state)

  expect(saving.effects).toContainEqual({
    type: "save",
    attempt: 2,
    server: "github",
    scope: "project",
    fingerprint: undefined,
    body: {
      args: ["-y", "server-github"],
      command: "npx",
      disabled: true,
      disabledTools: [],
      environment: { GITHUB_TOKEN: MCP_REDACTED },
      headers: {},
      transport: "stdio",
      url: "",
    },
  })
})

test("a late read for the server the reader moved away from is dropped", () => {
  const loading = replay([
    { type: "opened", target: EDIT },
    { type: "opened", target: { kind: "edit", name: "linear" } },
  ])

  expect(loading.state).toMatchObject({ status: "loading", attempt: 2 })

  const stale = transitionMcpEditor(loading.state, { type: "load.succeeded", attempt: 1, detail: detail() })

  expect(stale.state).toBe(loading.state)
  expect(selectMcpEditorDraft(stale.state)).toBeUndefined()

  const current = transitionMcpEditor(loading.state, {
    type: "load.succeeded",
    attempt: 2,
    detail: detail({ name: "linear", command: "linear-mcp" }),
  })

  expect(selectMcpEditorDraft(current.state)?.name).toBe("linear")
})

test("a save that failed keeps the draft the reader typed", () => {
  const draft: McpEditorDraft = entry("global", "mine", { command: "npx", args: ["-y"] })
  const saving = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft },
    { type: "save.requested" },
  ])

  const failed = transitionMcpEditor(saving.state, {
    type: "save.failed",
    attempt: 2,
    message: "The server is unavailable",
    conflict: false,
  })

  expect(failed.state.status).toBe("failed")
  expect(selectMcpEditorMessage(failed.state)).toBe("The server is unavailable")
  expect(selectMcpEditorDraft(failed.state)).toEqual(draft)
  expect(selectMcpEditorConflict(failed.state)).toBe(false)
  // Nothing was read again, so the form keeps showing what the reader had.
  expect(failed.effects).toEqual([])
})

test("a save refused because the declaration changed on disk asks the reader to reopen it", () => {
  const draft: McpEditorDraft = entry("project", "github", { command: "npx@latest" })
  const saving = replay([
    { type: "opened", target: EDIT },
    { type: "load.succeeded", attempt: 1, detail: detail() },
    { type: "draft.changed", draft },
    { type: "save.requested" },
  ])

  const conflicted = transitionMcpEditor(saving.state, {
    type: "save.failed",
    attempt: 2,
    message: "This declaration changed on disk",
    conflict: true,
  })

  expect(selectMcpEditorConflict(conflicted.state)).toBe(true)
  expect(selectMcpEditorCanSave(conflicted.state)).toBe(false)

  // Saving the stale basis again would only be refused again.
  const again = transitionMcpEditor(conflicted.state, { type: "save.requested" })

  expect(again.state).toBe(conflicted.state)
  expect(again.effects).toEqual([])

  // Reopening reads the declaration again, discarding the basis that is no longer on disk.
  const reopened = transitionMcpEditor(conflicted.state, { type: "retry.requested" })

  expect(reopened.state).toMatchObject({ status: "loading", attempt: 3 })
  expect(reopened.effects).toEqual([{ type: "load", attempt: 3, server: "github" }])
})

test("closing is refused while a save is in flight", () => {
  const saving = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "mine", { command: "npx" }) },
    { type: "save.requested" },
  ])

  expect(selectMcpEditorCanClose(saving.state)).toBe(false)

  const closed = transitionMcpEditor(saving.state, { type: "close.requested" })

  expect(closed.state).toBe(saving.state)
  expect(closed.effects).toEqual([])
})

test("closing a form the reader left alone closes the dialog", () => {
  const ready = replay([{ type: "opened", target: NEW }])

  expect(selectMcpEditorCanClose(ready.state)).toBe(true)

  const closed = transitionMcpEditor(ready.state, { type: "close.requested" })

  expect(closed.state).toEqual({ status: "closed", issued: 1 })
  expect(closed.effects).toEqual([{ type: "close" }])
})

test("a retried save does not adopt the answer of the save before it", () => {
  const failed = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "mine", { command: "npx" }) },
    { type: "save.requested" },
    { type: "save.failed", attempt: 2, message: "Network unreachable", conflict: false },
  ])

  const retried = transitionMcpEditor(failed.state, { type: "save.requested" })

  expect(retried.state).toMatchObject({ status: "saving", attempt: 3 })

  const late = transitionMcpEditor(retried.state, { type: "save.succeeded", attempt: 2 })

  expect(late.state).toBe(retried.state)
  expect(late.effects).toEqual([])
})

test("a successful save asks the list to read again and the dialog to close", () => {
  const saving = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "mine", { command: "npx" }) },
    { type: "save.requested" },
  ])

  const saved = transitionMcpEditor(saving.state, { type: "save.succeeded", attempt: 2 })

  expect(saved.state.status).toBe("saved")
  expect(saved.effects.map((effect) => effect.type)).toEqual(["refresh", "close"])
})

test("a draft that is not valid yet is refused with its issues instead of a request", () => {
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "my server", { command: "" }) },
  ])

  const refused = transitionMcpEditor(ready.state, { type: "save.requested" })

  expect(refused.effects).toEqual([])
  expect(refused.state.status).toBe("ready")
  expect(selectMcpEditorIssues(refused.state)).toEqual(["name.invalid", "transport.required"])
})

test("the issues follow what the reader types once they have been shown", () => {
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "mine", { command: "" }) },
    { type: "save.requested" },
  ])

  expect(selectMcpEditorIssues(ready.state)).toEqual(["transport.required"])

  const fixed = transitionMcpEditor(ready.state, {
    type: "draft.changed",
    draft: entry("project", "mine", { command: "npx" }),
  })

  expect(selectMcpEditorIssues(fixed.state)).toEqual([])
})

test("an entry that names only a URL is read as a remote declaration", () => {
  const typed = entry("project", "remote", {
    url: "https://example.com/mcp",
    headers: { Authorization: "Bearer x" },
  })

  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: typed },
  ])

  expect(selectMcpEditorIssues(ready.state)).toEqual([])

  const saving = replay([{ type: "save.requested" }], ready.state)

  expect(saving.effects).toContainEqual(
    expect.objectContaining({
      type: "save",
      body: expect.objectContaining({
        transport: "http",
        url: "https://example.com/mcp",
        headers: { Authorization: "Bearer x" },
      }),
    }),
  )
})

test("an entry with neither a command nor a url is refused", () => {
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "mine", { type: "stdio" }) },
  ])

  const refused = transitionMcpEditor(ready.state, { type: "save.requested" })

  expect(refused.effects).toEqual([])
  expect(selectMcpEditorIssues(refused.state)).toEqual(["transport.required"])
})

test("a blank name is what a declaration without one is refused for", () => {
  const ready = replay([
    { type: "opened", target: NEW },
    { type: "draft.changed", draft: entry("project", "", { command: "npx" }) },
  ])

  const refused = transitionMcpEditor(ready.state, { type: "save.requested" })

  expect(selectMcpEditorIssues(refused.state)).toEqual(["name.blank"])
})

test("an untouched declaration has nothing to write back", () => {
  expect(selectMcpEditorCanSave(LOADED)).toBe(false)

  const edited = transitionMcpEditor(LOADED, {
    type: "draft.changed",
    draft: {
      ...(selectMcpEditorDraft(LOADED) as McpEditorDraft),
      json: JSON.stringify({ type: "stdio", command: "npx@latest" }, null, 2),
    },
  })

  expect(selectMcpEditorCanSave(edited.state)).toBe(true)
})

test("a draft typed into a failed read returns to the form, and Retry reads again", () => {
  const failed = replay([
    { type: "opened", target: EDIT },
    { type: "load.failed", attempt: 1, message: "Could not read" },
  ])

  expect(selectMcpEditorDraft(failed.state)).toBeUndefined()
  expect(selectMcpEditorMessage(failed.state)).toBe("Could not read")

  const retried = transitionMcpEditor(failed.state, { type: "retry.requested" })

  expect(retried.state).toMatchObject({ status: "loading", attempt: 2 })
  expect(retried.effects).toEqual([{ type: "load", attempt: 2, server: "github" }])
})

test("a disposed editor stops accepting results", () => {
  const loading = replay([{ type: "opened", target: EDIT }])
  const disposed = transitionMcpEditor(loading.state, { type: "disposed" })

  expect(disposed.state).toEqual({ status: "closed", issued: 1 })

  const late = transitionMcpEditor(disposed.state, { type: "load.succeeded", attempt: 1, detail: detail() })

  expect(late.state).toBe(disposed.state)
  expect(late.effects).toEqual([])
})
