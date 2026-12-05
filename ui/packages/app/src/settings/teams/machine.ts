import type { TeamInfo, TeamMemberInfo, TeamSaveTeam } from "@opencode/client/promise"

/**
 * One MCP entry as the config spells it: a tool of a server, or the whole server.
 *
 * The canonical spelling lives here and nowhere else on the client: the picker
 * writes it, the row shows it, and the server parses it with the same rule
 * (`server/tool`, `server/*`, one slash only).
 */
export type McpPick = {
  readonly server: string
  /** The tool's own name, or "*" for every tool the server declares. */
  readonly tool: string
}

/** parsePick reads one configured entry back into its two halves. */
export function parsePick(entry: string): McpPick | undefined {
  const trimmed = entry.trim()
  if (trimmed === "") return undefined

  const slash = trimmed.indexOf("/")
  if (slash <= 0 || slash === trimmed.length - 1) return undefined

  const server = trimmed.slice(0, slash).trim()
  const tool = trimmed.slice(slash + 1).trim()
  // A second slash means the entry was written as something else; the server
  // refuses it too, so the page must not produce it.
  if (server === "" || tool === "" || tool.includes("/")) return undefined

  return { server, tool }
}

/** formatPick is the canonical text of a pick. */
export function formatPick(pick: McpPick): string {
  return `${pick.server}/${pick.tool}`
}

/** parsePicks reads a configured list, dropping what does not parse. */
export function parsePicks(entries: readonly string[]): McpPick[] {
  return entries.map(parsePick).filter((pick): pick is McpPick => pick !== undefined)
}

/** hasPick reports whether the list already grants this tool. */
export function hasPick(entries: readonly string[], server: string, tool: string): boolean {
  return parsePicks(entries).some((pick) => pick.server === server && (pick.tool === "*" || pick.tool === tool))
}

/** hasServer reports whether the list already grants the whole server. */
export function hasServer(entries: readonly string[], server: string): boolean {
  return parsePicks(entries).some((pick) => pick.server === server && pick.tool === "*")
}

/**
 * togglePick flips one tool in a clearance list.
 *
 * Granting a tool removes a whole-server grant first: keeping both would leave
 * the reader looking at "整台" while only one tool was ticked, and the config
 * would carry a redundant line.
 */
export function togglePick(entries: readonly string[], pick: McpPick): string[] {
  const picks = parsePicks(entries)
  const already = picks.some((entry) => entry.server === pick.server && entry.tool === pick.tool)

  const next = already
    ? picks.filter((entry) => !(entry.server === pick.server && entry.tool === pick.tool))
    : [...picks.filter((entry) => !(entry.server === pick.server && entry.tool === "*")), pick]

  return next.map(formatPick)
}

/**
 * toggleServer flips a whole-server grant.
 *
 * Ticking the server drops the per-tool entries of that server: the whole server
 * already covers them, and the settings page is meant to be read at a glance.
 */
export function toggleServer(entries: readonly string[], server: string): string[] {
  const picks = parsePicks(entries)
  const already = picks.some((entry) => entry.server === server && entry.tool === "*")

  const next = already
    ? picks.filter((entry) => entry.server !== server)
    : [...picks.filter((entry) => entry.server !== server), { server, tool: "*" }]

  return next.map(formatPick)
}

/** splitList reads a comma-separated field the way the server reads it. */
export function splitList(value: string): string[] {
  return value
    .split(",")
    .map((entry) => entry.trim())
    .filter((entry) => entry !== "")
}

/** joinList is the field form of a list. */
export function joinList(values: readonly string[]): string {
  return values.join(", ")
}

/**
 * buildSaveTeam is the request body for one team.
 *
 * Only the configured half crosses over. The windows, prices and net figures are
 * computed from the model catalog on the way out, so sending them back would let
 * a stale page write a budget the server cannot verify — and the contract does
 * not accept them.
 */
export function buildSaveTeam(draft: TeamInfo, name: string): TeamSaveTeam {
  const members = (list: readonly TeamMemberInfo[]) => list
    .filter((member) => member.model.trim() !== "")
    .map((member) => ({
      model: member.model.trim(),
      ...(member.timeout_seconds ? { timeout_seconds: member.timeout_seconds } : {}),
      ...(member.context_window_override ? { context_window_override: member.context_window_override } : {}),
    }))

  return {
    name: name.trim(),
    leadership: {
      members: members(draft.leadership.members),
      scope: { skills: draft.leadership.scope.skills, mcp: draft.leadership.scope.mcp },
    },
    staff: {
      members: members(draft.staff.members),
      scope: { skills: draft.staff.scope.skills, mcp: draft.staff.scope.mcp },
    },
  }
}

/** emptyMember is a blank seat for the "add member" button. */
export function emptyMember(): { model: string; net_tokens: number } {
  return { model: "", net_tokens: 0 }
}

/**
 * addMember appends a picked model and refuses a duplicate.
 *
 * The picker is a dialog, so the same model can be picked twice by accident; two
 * rows for one model would make the leader read a roster that names the same
 * member twice.
 */
export function addMember(
  members: readonly TeamMemberInfo[],
  model: string,
): TeamMemberInfo[] {
  const value = model.trim()
  if (!value || members.some((member) => member.model === value)) return [...members]
  return [...members, { model: value, net_tokens: 0 }]
}

export function removeMember<T>(members: readonly T[], index: number): T[] {
  return members.filter((_, position) => position !== index)
}

/**
 * serverSelection is the tri-state a tree's parent node must show
 * (设计指南 7.2.9：父级分支应反映子级的选择状态).
 *
 * "all" and "none" are the ordinary answers; "partial" is the one a checkbox
 * cannot express on its own, which is why it is computed here instead of being
 * left to each call site.
 */
export function serverSelection(
  entries: readonly string[],
  server: string,
  tools: readonly string[],
): "all" | "partial" | "none" {
  if (hasServer(entries, server)) return "all"
  if (tools.length === 0) return "none"

  const picked = tools.filter((tool) => hasPick(entries, server, tool)).length
  if (picked === 0) return "none"
  return picked === tools.length ? "all" : "partial"
}

/**
 * removePick drops one configured entry: the cascade's own delete
 * (设计指南 7.2.3：级联选择应提供已选内容的便捷删除操作).
 */
export function removePick(entries: readonly string[], entry: string): string[] {
  const trimmed = entry.trim()
  return entries.map((value) => value.trim()).filter((value) => value !== trimmed)
}

/** selectAll answers 全选 for a flat option list. */
export function selectAll(options: readonly string[]): string[] {
  return options.map((option) => option.trim()).filter((option) => option !== "")
}

/** invertSelection answers 反选: what was not selected becomes selected. */
export function invertSelection(selected: readonly string[], options: readonly string[]): string[] {
  const chosen = new Set(selected.map((value) => value.trim()))
  return options.map((option) => option.trim()).filter((option) => option !== "" && !chosen.has(option))
}

/** selectAllServers grants every MCP server whole. */
export function selectAllServers(servers: readonly string[]): string[] {
  return servers.map((server) => `${server.trim()}/*`).filter((entry) => entry !== "/*")
}

/**
 * invertServers answers 反选 for the MCP tree at server level.
 *
 * A server the reader can see as checked *or* partly checked counts as selected,
 * so inverting it clears every entry of that server; a server with nothing
 * selected gains a whole-server grant. That is what the checkbox under the
 * pointer appears to do.
 */
export function invertServers(entries: readonly string[], servers: readonly string[]): string[] {
  const picks = parsePicks(entries)
  const names = servers.map((server) => server.trim()).filter((server) => server !== "")
  const listed = new Set(names)

  const kept = picks.filter((pick) => !listed.has(pick.server)).map(formatPick)
  const inverted = names
    .filter((server) => !picks.some((pick) => pick.server === server))
    .map((server) => `${server}/*`)

  return [...kept, ...inverted]
}
