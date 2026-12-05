// The form of one MCP server declaration: what the editor holds while the reader types, and
// the two pure conversions around it — a declaration read from the server becomes a draft, and
// a draft becomes the body a save sends back.
//
// Nothing here decides a phase; `editor-machine.ts` owns that.

import type { McpServerDetail, McpServerSetBody } from "@opencode/client/promise"

/** What the server sends in place of a value it stores and will not reveal. */
export const MCP_REDACTED = "<redacted>"

export type McpScope = McpServerDetail["scope"]
export type McpTransport = McpServerDetail["transport"]

/** A declaration to edit, or a blank one to add. */
export type McpEditorTarget =
  | { readonly kind: "new"; readonly scope: McpScope }
  | { readonly kind: "edit"; readonly name: string }

/**
 * One environment variable or header value. A value the server stores arrives as `MCP_REDACTED`,
 * so the draft only remembers that one exists: `kept` sends the marker back untouched, which is
 * how the server learns to keep what it already has.
 */
export type McpEditorRowValue =
  | { readonly kind: "kept" }
  | { readonly kind: "typed"; readonly text: string }

export type McpEditorRow = {
  readonly key: string
  readonly value: McpEditorRowValue
}

/**
 * What the form holds. Both transports' fields are kept side by side, so switching transport
 * never clears what the reader typed for the other one.
 */
export type McpEditorDraft = {
  /** The declaration's name, which is its key on disk. Fixed once it exists. */
  readonly name: string
  readonly scope: McpScope
  readonly transport: McpTransport
  readonly command: string
  /** One entry per line of the arguments field; a blank line a textarea leaves behind stays here. */
  readonly args: readonly string[]
  readonly url: string
  readonly environment: readonly McpEditorRow[]
  readonly headers: readonly McpEditorRow[]
  readonly disabled: boolean
  /** The tools the reader switched off, seeded from the ones the server reports as disabled. */
  readonly disabledTools: readonly string[]
}

/** Why a draft cannot be saved, one code per field, named after its message key. */
export type McpEditorIssue = "name.blank" | "name.invalid" | "command.required" | "url.required" | "args.blank"

export const MCP_TRANSPORTS: readonly McpTransport[] = ["stdio", "http", "sse"]

export const MCP_SCOPES: readonly McpScope[] = ["project", "global"]

/** A declaration that is not on disk yet. */
export function blankDraft(scope: McpScope): McpEditorDraft {
  return {
    name: "",
    scope,
    transport: "stdio",
    command: "",
    args: [],
    url: "",
    environment: [],
    headers: [],
    disabled: false,
    disabledTools: [],
  }
}

/** The draft a read declaration opens with. */
export function draftFromDetail(detail: McpServerDetail): McpEditorDraft {
  return {
    name: detail.name,
    scope: detail.scope,
    transport: detail.transport,
    command: detail.command,
    args: [...detail.args],
    url: detail.url,
    environment: rowsFromRecord(detail.environment),
    headers: rowsFromRecord(detail.headers),
    disabled: detail.disabled,
    disabledTools: disabledToolNames(detail),
  }
}

/**
 * The tools a declaration currently keeps off. The config field is what the server wrote, and a
 * tool it reports as not enabled is switched off even when the two disagree, so neither is lost:
 * the list the editor writes back turns every one of them back into a disabled tool.
 */
export function disabledToolNames(detail: McpServerDetail): readonly string[] {
  const names = [...detail.disabledTools]

  for (const tool of detail.tools) if (!tool.enabled && !names.includes(tool.name)) names.push(tool.name)

  return names
}

export function rowsFromRecord(record: { readonly [key: string]: string }): readonly McpEditorRow[] {
  return Object.entries(record).map(([key, value]) => ({
    key,
    value: value === MCP_REDACTED ? { kind: "kept" } : { kind: "typed", text: value },
  }))
}

/**
 * The record a save sends. A row with a blank key names nothing and is dropped, and a `kept` row
 * sends the redaction marker so the server keeps the value it stores.
 */
export function recordFromRows(rows: readonly McpEditorRow[]): { [key: string]: string } {
  const record: { [key: string]: string } = {}

  for (const row of rows) {
    const key = row.key.trim()

    if (!key) continue
    record[key] = row.value.kind === "kept" ? MCP_REDACTED : row.value.text
  }

  return record
}

/**
 * The arguments without the blank lines a textarea leaves behind when the reader presses Enter at
 * the end. A blank line *between* two arguments stays, so validation can refuse it.
 */
export function pendingArgs(args: readonly string[]): readonly string[] {
  let end = args.length

  while (end > 0 && args[end - 1]!.trim() === "") end -= 1

  return args.slice(0, end)
}

/** What is wrong with a draft, empty when it can be saved. */
export function draftIssues(draft: McpEditorDraft): readonly McpEditorIssue[] {
  const issues: McpEditorIssue[] = []
  const name = draft.name.trim()

  if (!name) issues.push("name.blank")
  else if (/[\s/\\]/.test(name)) issues.push("name.invalid")

  if (draft.transport === "stdio") {
    if (!draft.command.trim()) issues.push("command.required")
  } else if (!draft.url.trim()) issues.push("url.required")

  // Only the stdio fields are visible for a stdio server, so only they can block its save.
  if (draft.transport === "stdio" && pendingArgs(draft.args).some((arg) => arg.trim() === "")) issues.push("args.blank")

  return issues
}

/** The body a save sends for this draft. */
export function bodyFromDraft(draft: McpEditorDraft): McpServerSetBody {
  return {
    // A blank line is not an argument; a valid stdio draft has none, and one left over from a
    // transport the reader switched away from is dropped rather than sent.
    args: pendingArgs(draft.args).filter((arg) => arg.trim() !== ""),
    command: draft.command,
    disabled: draft.disabled,
    disabledTools: [...draft.disabledTools],
    environment: recordFromRows(draft.environment),
    headers: recordFromRows(draft.headers),
    transport: draft.transport,
    url: draft.url,
  }
}

