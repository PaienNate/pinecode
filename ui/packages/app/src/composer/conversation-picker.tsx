import { createMemo, createSignal, onMount, Show } from "solid-js"
import { Dialog, DialogBody, DialogTitle } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { Icon } from "@opencode/ui/icon"
import { SearchList, SearchHighlight } from "@opencode/ui/search-list"
import type { TeamInfo } from "@opencode/client/promise"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import type { ModelSelection } from "@/providers/models/selection"
import { conversationOptions, type ConversationOption } from "./conversation-options"
import "@/shell/commands/dialog.css"
import "@/providers/models/select-dialog.css"

export type ConversationTarget = {
  team: () => string | undefined
  select: (option: ConversationOption) => Promise<void>
}

export function ConversationPicker(props: { model: ModelSelection; target: ConversationTarget }) {
  const language = useLanguage()
  const sdk = useServerSDK()
  const dialog = useDialog()
  const [teams, setTeams] = createSignal<TeamInfo[]>([])
  const [query, setQuery] = createSignal("")
  const [saving, setSaving] = createSignal(false)
  const failed = (error: unknown) =>
    showToast({
      variant: "error",
      title: language.t("common.requestFailed"),
      description: formatServerError(error, language.t),
    })
  onMount(() => {
    void sdk.api.team.list().then((res) => setTeams(res.data), failed)
  })
  const rows = createMemo(() =>
    conversationOptions(
      teams(),
      props.model.list().filter((m) => props.model.visible({ providerID: m.provider.id, modelID: m.id })),
      query(),
    ),
  )
  const selected = (row: ConversationOption) =>
    row.kind === "team"
      ? props.target.team() === row.name
      : !props.target.team() &&
        props.model.key()?.modelID === row.key.modelID &&
        props.model.key()?.providerID === row.key.providerID
  const leadName = (row: ConversationOption) => (row.kind === "team" ? row.lead : undefined)
  const select = async (row: ConversationOption) => {
    if (saving()) return
    setSaving(true)
    try {
      await props.target.select(row)
      dialog.close()
    } catch (error) {
      failed(error)
    } finally {
      setSaving(false)
    }
  }
  return (
    <Dialog class="command-palette model-dialog" size="large" fit>
      <div class="sr-only">
        <DialogTitle>{language.t("dialog.model.select.title")}</DialogTitle>
      </div>
      <DialogBody class="command-palette-body">
        <SearchList
          query={query()}
          onQuery={setQuery}
          placeholder={language.t("dialog.model.teamSearch")}
          label={language.t("dialog.model.select.title")}
          items={rows()}
          key={(row) => row.id}
          section={(row) => row.group}
          header={(row) => (row.kind === "team" ? language.t("settings.teams.title") : row.provider)}
          empty={language.t("dialog.model.empty")}
          onSelect={(row) => void select(row)}
        >
          {(row, attrs) => (
            <button type="button" {...attrs} disabled={saving()} data-option-key={row().id}>
              <span class="w-4 shrink-0">
                <Show when={selected(row())}>
                  <Icon name="check" size="small" />
                </Show>
              </span>
              <span class="min-w-0 flex-1 truncate text-start">
                <SearchHighlight text={row().name} />
              </span>
              <Show when={leadName(row())}>
                {(lead) => (
                  <span class="truncate text-11-regular text-v2-text-text-muted">
                    {language.t("settings.teams.lead.short")} · {lead()}
                  </span>
                )}
              </Show>
            </button>
          )}
        </SearchList>
      </DialogBody>
    </Dialog>
  )
}
