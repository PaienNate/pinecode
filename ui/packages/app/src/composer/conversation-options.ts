import { matchesModelSearch } from "@/providers/models/search"
import type { TeamInfo } from "@opencode/client/promise"

type Model = { id: string; name: string; provider: { id: string; name: string } }
export type ConversationOption = {
  id: string
  name: string
  group: string
  key: { providerID: string; modelID: string }
} & ({ kind: "team"; lead: string } | { kind: "model"; provider: string })

export function conversationOptions(
  teams: readonly TeamInfo[],
  models: readonly Model[],
  query: string,
): ConversationOption[] {
  const teamRows = teams.flatMap((team): ConversationOption[] => {
    const ref = team.leadership.members[0]?.model ?? ""
    const slash = ref.indexOf("/")
    if (slash < 1) return []
    const lead = ref.slice(slash + 1)
    return matchesModelSearch(query, [team.name, lead])
      ? [
          {
            kind: "team",
            id: `team:${team.name}`,
            name: team.name,
            group: "teams",
            lead,
            key: { providerID: ref.slice(0, slash), modelID: ref },
          },
        ]
      : []
  })
  return [
    ...teamRows.sort((a, b) => a.name.localeCompare(b.name)),
    ...models
      .filter((m) => matchesModelSearch(query, [m.name, m.id, m.provider.name]))
      .toSorted(
        (a, b) =>
          a.provider.name.localeCompare(b.provider.name) ||
          a.provider.id.localeCompare(b.provider.id) ||
          a.name.localeCompare(b.name),
      )
      .map(
        (m): ConversationOption => ({
          kind: "model",
          id: `model:${m.id}`,
          name: m.name,
          group: `provider:${m.provider.id}`,
          provider: m.provider.name,
          key: { providerID: m.provider.id, modelID: m.id },
        }),
      ),
  ]
}
