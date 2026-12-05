import type { TeamInfo } from "@opencode/client/promise"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Icon } from "@opencode/ui/icon"
import { For, Show, createSignal, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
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

  const [teams, setTeams] = createSignal<TeamInfo[]>([])

  const load = async () => {
    try {
      const response = await sdk.api.team.list()
      setTeams(readList<TeamInfo>(response))
    } catch (error) {
      showToast({ title: language.t("common.requestFailed"), description: formatServerError(error, language.t) })
    }
  }

  onMount(() => {
    void load()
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
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <h2 class="settings-tab-title">{language.t("settings.teams.title")}</h2>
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
          <div data-component="settings-list">
            <Show
              when={teams().length > 0}
              fallback={
                <p class="py-3 text-13-regular text-v2-text-text-muted">{language.t("settings.teams.empty.title")}</p>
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
                    <span class="min-w-0 flex-1 truncate text-13-regular">{team.name}</span>
                    <span class="text-11-regular text-v2-text-text-muted">{team.leadership.members[0]?.model ?? ""}</span>
                    <span class="text-11-regular text-v2-text-text-muted">{team.staff.members.length}</span>
                    <Icon name="chevron-right" size="small" class="text-v2-icon-icon-muted" />
                  </button>
                )}
              </For>
            </Show>
          </div>
        </section>
      </div>
    </>
  )
}

const readList = <T,>(response: unknown): T[] => {
  const body = (response as { data?: unknown } | undefined)?.data ?? response
  const list = (body as { data?: unknown } | undefined)?.data ?? body
  return Array.isArray(list) ? (list as T[]) : []
}
