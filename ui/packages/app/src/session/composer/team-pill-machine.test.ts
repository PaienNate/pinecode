import { describe, expect, test } from "bun:test"
import type { TeamInfo } from "@opencode/client/promise"
import { pillLabel, readTeams, switchInput, teamOptions } from "./team-pill-machine"

const team = (name: string, members: number): TeamInfo => ({
  name,
  leadership: { members: [], scope: { skills: [], mcp: [] } },
  staff: {
    members: Array.from({ length: members }, () => ({ model: "local/qwen3-flash", net_tokens: 0 })),
    scope: { skills: [], mcp: [] },
  },
})

describe("team pill machine", () => {
  test("the menu lists every team, marks the current one, and offers single-model last", () => {
    const options = teamOptions([team("crew-a", 2), team("crew-b", 1)], "crew-b")

    expect(options.map((option) => option.name)).toEqual(["crew-a", "crew-b", ""])
    expect(options[1]?.active).toBe(true)
    expect(options[0]?.active).toBe(false)
    expect(options[2]).toMatchObject({ leave: true, active: false })
    expect(options[0]?.members).toBe(2)
  })

  test("a session on a single model marks the leave row", () => {
    const options = teamOptions([team("crew-a", 0)], "")
    expect(options.at(-1)).toMatchObject({ leave: true, active: true })
    expect(options[0]?.active).toBe(false)
  })

  test("an empty team list still offers the single-model row", () => {
    const options = teamOptions([], undefined)
    expect(options).toHaveLength(1)
    expect(options[0]?.leave).toBe(true)
  })

  test("the switch argument is flat, because the adapter splits it", () => {
    // {path, body} 会把两个键一起塞进 body，服务端就会因为缺 team 回 422。
    expect(switchInput("ses_1", "crew-a")).toEqual({ sessionID: "ses_1", team: "crew-a" })
    expect(Object.keys(switchInput("ses_1", "crew-a"))).toEqual(["sessionID", "team"])
  })

  test("the pill names the team, or says the session runs on one model", () => {
    expect(pillLabel("crew-a", "单干")).toBe("crew-a")
    expect(pillLabel("  ", "单干")).toBe("单干")
    expect(pillLabel(undefined, "No team")).toBe("No team")
  })

  test("reads either envelope the client may hand back", () => {
    expect(readTeams({ data: [team("crew-a", 1)] })).toHaveLength(1)
    expect(readTeams({ data: { data: [team("crew-a", 1)] } })).toHaveLength(1)
    expect(readTeams(undefined)).toEqual([])
    expect(readTeams({ data: null })).toEqual([])
  })
})
