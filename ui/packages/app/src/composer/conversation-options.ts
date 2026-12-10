import { matchesModelSearch } from "@/providers/models/search"
import type { TeamInfo } from "@opencode/client/promise"

type Model = { id: string; name: string; provider: { id: string; name: string } }
export type ConversationOption = {
  id: string
  name: string
  group: string
  key: { providerID: string; modelID: string }
} & ({ kind: "team"; lead: string } | { kind: "model"; provider: string })

export function splitTeamModelRef(reference: string) {
  const trimmed = reference.trim()
  const hash = trimmed.indexOf("#")
  const base = hash === -1 ? trimmed : trimmed.slice(0, hash)
  const variant = hash === -1 ? undefined : trimmed.slice(hash + 1) || undefined
  const slash = base.indexOf("/")
  if (slash < 1) return undefined
  return {
    providerID: base.slice(0, slash),
    modelID: base,
    bareModelID: base.slice(slash + 1),
    variant,
  }
}

export function conversationOptions(
  teams: readonly TeamInfo[],
  models: readonly Model[],
  query: string,
): ConversationOption[] {
  const teamRows = teams.flatMap((team): ConversationOption[] => {
    const parsed = splitTeamModelRef(team.leadership.members[0]?.model ?? "")
    if (!parsed) return []
    const lead = parsed.variant ? `${parsed.bareModelID}#${parsed.variant}` : parsed.bareModelID
    return matchesModelSearch(query, [team.name, lead, parsed.bareModelID])
      ? [
          {
            kind: "team",
            id: `team:${team.name}`,
            name: team.name,
            group: "teams",
            lead,
            key: { providerID: parsed.providerID, modelID: parsed.modelID },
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
