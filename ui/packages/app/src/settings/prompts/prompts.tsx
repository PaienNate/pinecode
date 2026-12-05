import { Button } from "@opencode/ui/button"
import { useBeforeLeave } from "@solidjs/router"
import { createSignal, For, onCleanup, onMount, Show, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"

import { transition, type Editor } from "./machine"

const labels = {
  agent: "settings.prompts.agent",
  leader: "settings.prompts.leader",
  staff: "settings.prompts.staff",
  title: "settings.prompts.titleTask",
  summary: "settings.prompts.summary",
  "summary-update": "settings.prompts.update",
} as const
const groups = [
  ["settings.prompts.conversation", ["agent"]],
  ["settings.teams.title", ["leader", "staff"]],
  ["settings.prompts.auxiliary", ["title", "summary", "summary-update"]],
] as const

export function SettingsPrompts(props: { headerAction?: JSX.Element }) {
  const sdk = useServerSDK()
  const language = useLanguage()
  const [state, set] = createSignal<Editor>({ status: "loading" })
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const editor = () => {
    const value = state()
    return value.status === "editing" || value.status === "saving" ? value : undefined
  }
  const dirty = () => {
    const value = editor()
    return !!value && value.draft !== value.selected.source
  }
  const canLeave = () => !dirty() || window.confirm(language.t("settings.prompts.discard"))
  useBeforeLeave((event) => {
    if (!canLeave()) event.preventDefault()
  })
  const load = async () => {
    set({ status: "loading" })
    try {
      const result = await sdk.api.config.prompts.list({}, { signal: controller.signal })
      const items = result.data
      if (!items?.length) throw new Error(language.t("settings.prompts.empty"))
      set({ status: "editing", items, selected: items[0]!, draft: items[0]!.source })
    } catch (error) {
      if (!controller.signal.aborted) set({ status: "failed", error: formatServerError(error, language.t) })
    }
  }
  onMount(() => {
    void load()
    const unload = (e: BeforeUnloadEvent) => {
      if (dirty()) e.preventDefault()
    }
    window.addEventListener("beforeunload", unload)
    onCleanup(() => window.removeEventListener("beforeunload", unload))
  })
  const select = (key: string) => {
    const value = editor()
    if (!value || value.status === "saving" || value.selected.key === key || !canLeave()) return
    set(transition(value, { type: "select", key }))
  }
  const save = async (reset: boolean) => {
    const value = editor()
    if (!value || value.status === "saving" || (reset && !canLeave())) return
    set(transition(value, { type: "save" }))
    try {
      const selected = await sdk.api.config.prompts.save(
        { key: value.selected.key, ...(reset ? { reset: true } : { source: value.draft }) },
        { signal: controller.signal },
      )
      set((s) => transition(s, { type: "saved", item: selected }))
    } catch (error) {
      if (!controller.signal.aborted)
        set((s) => transition(s, { type: "failed", error: formatServerError(error, language.t) }))
    }
  }
  const failure = () => {
    const v = state()
    return v.status === "failed" ? v.error : undefined
  }
  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <h2 class="settings-tab-title">{language.t("settings.prompts.title")}</h2>
          {props.headerAction}
        </div>
      </div>
      <div class="settings-tab-body">
        <p>{language.t("settings.prompts.description")}</p>
        <Show when={state().status === "loading"}>{language.t("common.loading")}</Show>
        <Show when={failure()}>
          {(message) => (
            <div role="alert">
              {message()} <Button onClick={() => void load()}>{language.t("common.retry")}</Button>
            </div>
          )}
        </Show>
        <Show when={editor()}>
          {(v) => (
            <section class="settings-section flex flex-col gap-3">
              <label>
                {language.t("settings.prompts.template")}{" "}
                <select
                  value={v().selected.key}
                  disabled={v().status === "saving"}
                  onChange={(e) => {
                    select(e.currentTarget.value)
                    e.currentTarget.value = v().selected.key
                  }}
                >
                  <For each={groups}>
                    {(group) => (
                      <optgroup label={language.t(group[0])}>
                        <For each={group[1]}>{(key) => <option value={key}>{language.t(labels[key])}</option>}</For>
                      </optgroup>
                    )}
                  </For>
                </select>
              </label>
              <p>{language.t(v().selected.custom ? "settings.prompts.custom" : "settings.prompts.builtin")}</p>
              <label class="flex flex-col gap-1">
                {language.t("settings.prompts.text")}
                <textarea
                  class="min-h-48 w-full rounded border p-2 font-mono"
                  rows={10}
                  spellcheck={false}
                  disabled={v().status === "saving"}
                  value={v().draft}
                  onInput={(e) => set(transition(v(), { type: "edit", draft: e.currentTarget.value }))}
                />
              </label>
              <details>
                <summary>{language.t("settings.prompts.showDefault")}</summary>
                <pre class="whitespace-pre-wrap break-words">{v().selected.default}</pre>
              </details>
              <Show when={v().error}>
                <p role="alert">{v().error}</p>
              </Show>
              <div class="flex flex-wrap gap-2">
                <Button
                  disabled={v().status === "saving" || !dirty() || !v().draft.trim()}
                  onClick={() => void save(false)}
                >
                  {language.t("common.save")}
                </Button>
                <Button
                  variant="ghost"
                  disabled={!v().selected.custom || v().status === "saving"}
                  onClick={() => void save(true)}
                >
                  {language.t("settings.prompts.reset")}
                </Button>
              </div>
            </section>
          )}
        </Show>
      </div>
    </>
  )
}
