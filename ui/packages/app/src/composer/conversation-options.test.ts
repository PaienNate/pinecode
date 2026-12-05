import { expect, test } from "bun:test"
import { conversationOptions } from "./conversation-options"

const provider = { id: "p", name: "Provider" }
const models = [
  { id: "p/org/lead", name: "Lead", provider },
  { id: "p/free", name: "Free", provider },
]
const group = { members: [{ model: "p/org/lead", net_tokens: 30000 }], scope: { skills: [], mcp: [] } }
const teams = [{ name: "Crew", leadership: group, staff: group }]

test("a team and its lead are distinct options; each real model stays under its provider", () => {
  expect(conversationOptions(teams, models, "").map((row) => [row.id, row.group])).toEqual([
    ["team:Crew", "teams"],
    ["model:p/free", "provider:p"],
    ["model:p/org/lead", "provider:p"],
  ])
  expect(conversationOptions(teams, models, "org/lead").map((row) => row.kind)).toEqual(["team", "model"])
  expect(conversationOptions(teams, models, "Crew")[0]?.key).toEqual({ providerID: "p", modelID: "p/org/lead" })
})
