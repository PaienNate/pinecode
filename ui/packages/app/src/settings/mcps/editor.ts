// What the editor holds for one MCP server: its name, which file it belongs to, and the entry
// itself as JSON text.
//
// The entry is edited as the JSON a reader would write under `mcpServers` in mcp.json, because
// that IS the format: a form that mirrors it field by field is a second, lossy copy of it, and
// every field added to the file later would need the form to learn it first. Pasting an entry
// from another client's config, or from a README, then works with no conversion at all.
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

/** What the form holds. */
export type McpEditorDraft = {
  /** The declaration's name, which is its key on disk. Fixed once it exists. */
  readonly name: string
  readonly scope: McpScope
  /** The entry exactly as it would sit under mcpServers. */
  readonly json: string
}

/** Why a draft cannot be saved, one code per reason, named after its message key. */
export type McpEditorIssue =
  | "name.blank"
  | "name.invalid"
  | "json.invalid"
  | "json.object"
  | "transport.required"

export const MCP_SCOPES: readonly McpScope[] = ["project", "global"]

/**
 * What an empty editor starts from.
 *
 * It is the stdio example the MCP servers themselves document, so the reader has a working shape
 * to edit rather than an empty box, and the fields they must replace are obvious.
 */
export const MCP_TEMPLATE = `{
  "type": "stdio",
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-example"],
  "env": {}
}`

/** A declaration that is not on disk yet. */
export function blankDraft(scope: McpScope): McpEditorDraft {
  return { name: "", scope, json: MCP_TEMPLATE }
}

/** The draft a read declaration opens with. */
export function draftFromDetail(detail: McpServerDetail): McpEditorDraft {
  return {
    name: detail.name,
    scope: detail.scope,
    json: JSON.stringify(entryFromDetail(detail), null, 2),
  }
}

/**
 * The entry one declaration is written back as.
 *
 * Only what the server reported goes in, and only when it says something: an entry carrying
 * `"args": []` and `"env": {}` is noise the reader has to read past. Secrets stay in their
 * redacted form, which is the marker a save sends to keep what the file already holds.
 */
export function entryFromDetail(detail: McpServerDetail): { [key: string]: unknown } {
  const entry: { [key: string]: unknown } = { type: detail.transport }

  if (detail.transport === "stdio") {
    entry.command = detail.command
    if (detail.args.length > 0) entry.args = [...detail.args]
    if (Object.keys(detail.environment).length > 0) entry.env = { ...detail.environment }
  } else {
    entry.url = detail.url
    if (Object.keys(detail.headers).length > 0) entry.headers = { ...detail.headers }
  }

  if (detail.disabled) entry.disabled = true

  // The tools a declaration keeps off come from both what the config wrote and what the server
  // reports as not enabled, so neither source is lost on the way back.
  const names = [...detail.disabledTools]
  for (const tool of detail.tools) if (!tool.enabled && !names.includes(tool.name)) names.push(tool.name)
  if (names.length > 0) entry.disabledTools = names

  return entry
}

/** What reading the text gave: the entry, or the one reason it is not usable. */
export type McpEntryParse =
  | { readonly ok: true; readonly entry: { [key: string]: unknown } }
  | { readonly ok: false; readonly issue: McpEditorIssue }

/** Parses the entry text. */
export function parseEntry(json: string): McpEntryParse {
  let value: unknown

  try {
    value = JSON.parse(json)
  } catch {
    return { ok: false, issue: "json.invalid" }
  }

  if (typeof value !== "object" || value === null || Array.isArray(value)) return { ok: false, issue: "json.object" }

  const entry = value as { [key: string]: unknown }
  const transport = transportOf(entry)

  // Declaring a transport is not enough: the field that transport runs from has to be there, or the
  // server refuses the save with a 400. Catching it here keeps that refusal out of the round trip.
  if (!transport) return { ok: false, issue: "transport.required" }
  if (transport === "stdio" && textOf(entry.command).trim() === "") return { ok: false, issue: "transport.required" }
  if (transport !== "stdio" && textOf(entry.url).trim() === "") return { ok: false, issue: "transport.required" }

  return { ok: true, entry }
}

/**
 * The transport an entry declares, or the one it implies.
 *
 * An entry that names `type` uses it; one that does not is read from what it provides, which is
 * what mcp.json itself does, so pasting `{"command": "..."}` without a type still works.
 */
export function transportOf(entry: { [key: string]: unknown }): McpTransport | undefined {
  const declared = typeof entry.type === "string" ? entry.type.trim().toLowerCase() : ""

  switch (declared) {
    case "stdio":
    case "http":
    case "sse":
      return declared
    case "":
      if (typeof entry.command === "string" && entry.command.trim() !== "") return "stdio"
      if (typeof entry.url === "string" && entry.url.trim() !== "") return "http"
      return undefined
    default:
      return undefined
  }
}

/** What is wrong with a draft, empty when it can be saved. */
export function draftIssues(draft: McpEditorDraft): readonly McpEditorIssue[] {
  const issues: McpEditorIssue[] = []
  const name = draft.name.trim()

  if (!name) issues.push("name.blank")
  else if (/[\s/\\]/.test(name)) issues.push("name.invalid")

  const parsed = parseEntry(draft.json)
  if (!parsed.ok) issues.push(parsed.issue)

  return issues
}

/** The body a save sends for this draft. */
export function bodyFromDraft(draft: McpEditorDraft): McpServerSetBody {
  const parsed = parseEntry(draft.json)

  // A save is refused unless the text is usable, so an unusable one here means the caller skipped
  // validation; sending an empty body keeps the server the authority on what is acceptable.
  if (!parsed.ok) {
    return {
      transport: "stdio",
      command: "",
      args: [],
      environment: {},
      headers: {},
      url: "",
      disabled: false,
      disabledTools: [],
    }
  }

  const entry = parsed.entry
  const transport = transportOf(entry) ?? "stdio"

  return {
    transport,
    command: textOf(entry.command),
    args: stringsOf(entry.args),
    environment: recordOf(entry.env ?? entry.environment),
    headers: recordOf(entry.headers),
    url: textOf(entry.url),
    disabled: entry.disabled === true,
    disabledTools: stringsOf(entry.disabledTools),
  }
}

/**
 * The tools the entry keeps off, read straight from its text.
 *
 * This parse is deliberately looser than parseEntry: a draft the reader is still typing has no
 * usable transport yet, but the switches beside it must still show what they say.
 */
export function disabledToolsOf(json: string): readonly string[] {
  let value: unknown

  try {
    value = JSON.parse(json)
  } catch {
    return []
  }

  if (typeof value !== "object" || value === null || Array.isArray(value)) return []
  return stringsOf((value as { [key: string]: unknown }).disabledTools)
}

/**
 * The entry's text with one tool switched on or off.
 *
 * The switches edit the text rather than a copy of it, so what the reader saves is exactly what the
 * switches show. A list that ends up empty loses the key instead of leaving `"disabledTools": []`
 * for the next reader to puzzle over.
 */
export function withToolEnabled(json: string, tool: string, enabled: boolean): string {
  let value: unknown

  try {
    value = JSON.parse(json)
  } catch {
    return json
  }

  if (typeof value !== "object" || value === null || Array.isArray(value)) return json

  const entry = { ...(value as { [key: string]: unknown }) }
  const kept = disabledToolsOf(json).filter((name) => name !== tool)

  if (enabled) {
    if (kept.length > 0) entry.disabledTools = [...kept]
    else delete entry.disabledTools
  } else {
    entry.disabledTools = [...kept, tool]
  }

  return JSON.stringify(entry, null, 2)
}

/** A value read as text, empty when it is not a string. */
function textOf(value: unknown): string {
  return typeof value === "string" ? value : ""
}

/** A value read as a list of text, keeping only the entries that are text. */
function stringsOf(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value.filter((item): item is string => typeof item === "string")
}

/** A value read as a text-to-text record, keeping only the entries that are text. */
function recordOf(value: unknown): { [key: string]: string } {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return {}

  const record: { [key: string]: string } = {}
  for (const [key, item] of Object.entries(value as { [key: string]: unknown })) {
    if (typeof item === "string") record[key] = item
  }
  return record
}
