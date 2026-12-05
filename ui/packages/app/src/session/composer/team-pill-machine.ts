import type { TeamInfo } from "@opencode/client/promise"

/**
 * teamOptions is the hand-over menu: every configured team, the current one
 * marked, and the single-model answer last.
 *
 * The current team is listed too — a reader opening the menu should see where
 * they are, not infer it from an absence.
 */
export function teamOptions(
  teams: readonly TeamInfo[],
  current: string | undefined,
): { name: string; label: string; active: boolean; members: number; leave: boolean }[] {
  const rows = teams.map((team) => ({
    name: team.name,
    label: team.name,
    active: team.name === (current ?? ""),
    members: team.staff.members.length,
    leave: false,
  }))

  rows.push({
    name: "",
    label: "",
    active: (current ?? "") === "",
    members: 0,
    leave: true,
  })

  return rows
}

/**
 * switchInput is the flat argument the contract adapter takes: the session goes
 * to the path, the team to the body.
 *
 * The flat shape is not a style choice — `split()` builds the request from one
 * object, so `{path, body}` would put both keys in the body and the server would
 * answer 422 for the missing `team`.
 */
export function switchInput(sessionID: string, team: string): { sessionID: string; team: string } {
  return { sessionID, team }
}

/** pillLabel is what the pill shows: the team's name, or the single-model answer. */
export function pillLabel(current: string | undefined, fallback: string): string {
  const trimmed = (current ?? "").trim()
  return trimmed === "" ? fallback : trimmed
}

/** readTeams accepts either shape the generated client may hand back. */
export function readTeams(response: unknown): TeamInfo[] {
  const body = (response as { data?: unknown } | undefined)?.data ?? response
  const list = (body as { data?: unknown } | undefined)?.data ?? body
  return Array.isArray(list) ? (list as TeamInfo[]) : []
}
