import type { ModelInfo, ProviderInfo, TeamInfo } from "@opencode/client/promise"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Icon } from "@opencode/ui/icon"
import { For, Show, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { createTeamCollection, TeamCollectionStatus } from "./collection-view"
import { collectionValues } from "./collection"
import { DialogTeam } from "./team-dialog"

const emptyTeam = (): TeamInfo => ({
  name: "",
  leadership: { members: [{ model: "", net_tokens: 0 }], scope: { skills: [], mcp: [] } },
  staff: { members: [], scope: { skills: [], mcp: [] } },
})

/**
 * SettingsTeams is the cadre-team page.
 *
 * The page is the list and nothing else: a reader lands on their teams, opens one
 * to edit, and creates one from the header button. The editor is a dialog, the
 * same shape the Provider page uses for "add a provider" — a form that replaces
 * the whole page makes a small edit feel like a different screen.
 */
export function SettingsTeams(props: { directory?: string; headerAction?: JSX.Element }) {
  const language = useLanguage()
  const sdk = useServerSDK()
  const dialog = useDialog()

  const list = createTeamCollection<TeamInfo>(async (signal) => (await sdk.api.team.list({}, { signal })).data)
  const location = () => ({ directory: props.directory ?? "" })
  const models = createTeamCollection<ModelInfo>(async (signal) => (await sdk.api.model.list({ location: location() }, { signal })).data)
  const providers = createTeamCollection<ProviderInfo>(async (signal) => (await sdk.api.provider.list({ location: location() }, { signal })).data)
  const teams = () => collectionValues(list.state())
  const modelLabel = (reference: string) => {
    const model = collectionValues(models.state()).find((item) => item.id === reference)
    if (!model) return reference || "—"
    const provider = collectionValues(providers.state()).find((item) => item.id === model.providerID)
    return `${model.name} · ${provider?.name ?? model.providerID}`
  }
  const load = list.load
  onMount(() => {
    void load()
    void models.load()
    void providers.load()
  })

  const create = () =>
    void dialog.show(() => (
      <DialogTeam team={emptyTeam()} creating directory={props.directory} onDone={() => void load()} />
    ))

  const edit = (team: TeamInfo) =>
    void dialog.show(() => (
      <DialogTeam team={team} creating={false} directory={props.directory} onDone={() => void load()} />
    ))

  return (
    <>
      <div class="settings-tab-header settings-workflow-header">
        <div class="settings-tab-header-row">
          <div class="min-w-0">
            <h2 class="settings-tab-title">{language.t("settings.teams.title")}</h2>
            <p class="settings-workflow-description">{language.t("settings.teams.workflowDescription")}</p>
          </div>
          <div class="settings-tab-header-actions">
            {props.headerAction}
            <Button size="small" onClick={create}>
              <Icon name="grid-plus" size="small" />
              {language.t("settings.teams.new")}
            </Button>
          </div>
        </div>
      </div>

      <div class="settings-tab-body">
        <section class="settings-section">
          <TeamCollectionStatus type={list.state().type} retry={() => void load()} />
          <Show when={list.state().type === "ready"}>
            <div data-component="settings-list">
              <Show
                when={teams().length > 0}
                fallback={
                  <div class="flex flex-col items-start gap-2 py-3">
                    <p class="text-13-regular text-v2-text-text-muted">{language.t("settings.teams.empty.title")}</p>
                    <Button size="small" onClick={create}>{language.t("settings.teams.new")}</Button>
                  </div>
                }
              >
                <For each={teams()}>
                  {(team) => (
                    <button
                      type="button"
                      data-component="settings-row"
                      class="flex w-full items-center gap-2 text-left"
                      onClick={() => edit(team)}
                    >
                      <Icon name="branch-out" size="small" />
                      <span class="flex min-w-0 flex-1 flex-col gap-1">
                        <span class="truncate text-13-medium" title={team.name}>{team.name}</span>
                        <span class="truncate text-12-regular text-v2-text-text-muted" title={modelLabel(team.leadership.members[0]?.model ?? "")}>
                          {language.t("settings.teams.leaderModel", { model: modelLabel(team.leadership.members[0]?.model ?? "") })}
                        </span>
                      </span>
                      <span class="shrink-0 text-12-regular text-v2-text-text-muted">{language.t("settings.teams.staffCount", { count: team.staff.members.length })}</span>
                      <Icon name="chevron-right" size="small" class="text-v2-icon-icon-muted" />
                    </button>
                  )}
                </For>
              </Show>
            </div>
          </Show>
        </section>
      </div>
    </>
  )
}
