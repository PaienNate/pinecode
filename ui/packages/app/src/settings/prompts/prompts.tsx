import { Badge } from "@opencode/ui/badge"
import { writeClipboard } from "@opencode/session-ui/copy"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Textarea } from "@opencode/ui/textarea"
import { useBeforeLeave } from "@solidjs/router"
import { createMemo, createSignal, onCleanup, onMount, Show, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { showToast } from "@/shell/notifications/toast"

import { transition, type Editor } from "./machine"

const labels = {
  agent: "settings.prompts.agent",
  leader: "settings.prompts.leader",
  staff: "settings.prompts.staff",
  title: "settings.prompts.titleTask",
  summary: "settings.prompts.summary",
  "summary-update": "settings.prompts.update",
} as const

type PromptKey = keyof typeof labels

const groups: readonly (readonly [
  "settings.prompts.conversation" | "settings.teams.title" | "settings.prompts.auxiliary",
  readonly PromptKey[],
])[] = [
  ["settings.prompts.conversation", ["agent"]],
  ["settings.teams.title", ["leader", "staff"]],
  ["settings.prompts.auxiliary", ["title", "summary", "summary-update"]],
]

type TemplateOption = {
  key: PromptKey
  label: string
  group: string
}

function ConfirmDialog(props: {
  title: string
  description: string
  confirmLabel: string
  confirmVariant?: "danger" | "warning" | "submit"
  onConfirm: () => void
}) {
  const dialog = useDialog()
  const language = useLanguage()
  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitleGroup title={props.title} description={props.description} />
      </DialogHeader>
      <DialogFooter>
        <Button type="button" variant="neutral" onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button
          type="button"
          variant={props.confirmVariant ?? "danger"}
          onClick={() => {
            dialog.close()
            props.onConfirm()
          }}
        >
          {props.confirmLabel}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

export function SettingsPrompts(props: { headerAction?: JSX.Element }) {
  const sdk = useServerSDK()
  const language = useLanguage()
  const dialog = useDialog()
  const [state, set] = createSignal<Editor>({ status: "loading" })
  const [showDefault, setShowDefault] = createSignal(false)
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

  useBeforeLeave((event) => {
    if (!dirty()) return
    event.preventDefault()
    void dialog.show(() => (
      <ConfirmDialog
        title={language.t("settings.prompts.discard")}
        description={language.t("settings.prompts.discardDescription")}
        confirmLabel={language.t("settings.prompts.discardAction")}
        onConfirm={() => {
          const v = editor()
          if (v) set(transition(v, { type: "edit", draft: v.selected.source }))
          event.retry(true)
        }}
      />
    ))
  })

  const load = async () => {
    set({ status: "loading" })
    try {
      const result = await sdk.api.config.prompts.list({}, { signal: controller.signal })
      const items = result.data
      if (!items?.length) throw new Error(language.t("settings.prompts.empty"))
      set({ status: "editing", items, selected: items[0], draft: items[0].source })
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

  const applySelect = (key: string) => {
    const value = editor()
    if (!value || value.status === "saving" || value.selected.key === key) return
    set(transition(value, { type: "select", key }))
  }

  const select = (key: string) => {
    const value = editor()
    if (!value || value.status === "saving" || value.selected.key === key) return
    if (!dirty()) {
      applySelect(key)
      return
    }
    void dialog.show(() => (
      <ConfirmDialog
        title={language.t("settings.prompts.discard")}
        description={language.t("settings.prompts.discardDescription")}
        confirmLabel={language.t("settings.prompts.discardAction")}
        onConfirm={() => applySelect(key)}
      />
    ))
  }

  const save = async (reset: boolean) => {
    const value = editor()
    if (!value || value.status === "saving") return
    set(transition(value, { type: "save" }))
    try {
      const selected = await sdk.api.config.prompts.save(
        { key: value.selected.key, ...(reset ? { reset: true } : { source: value.draft }) },
        { signal: controller.signal },
      )
      set((s) => transition(s, { type: "saved", item: selected }))
      showToast({
        variant: "success",
        title: language.t(reset ? "settings.prompts.resetDone" : "settings.prompts.saved"),
      })
    } catch (error) {
      if (!controller.signal.aborted) {
        const message = formatServerError(error, language.t)
        set((s) => transition(s, { type: "failed", error: message }))
        showToast({ variant: "error", title: message })
      }
    }
  }

  const requestReset = () => {
    const value = editor()
    if (!value || !value.selected.custom || value.status === "saving") return
    void dialog.show(() => (
      <ConfirmDialog
        title={language.t("settings.prompts.resetConfirmTitle")}
        description={language.t("settings.prompts.resetConfirmDescription")}
        confirmLabel={language.t("settings.prompts.reset")}
        onConfirm={() => void save(true)}
      />
    ))
  }

  const copyDefault = async () => {
    const value = editor()
    if (!value) return
    const ok = await writeClipboard(value.selected.default)
    if (ok) {
      showToast({ variant: "success", title: language.t("settings.prompts.copied") })
    } else {
      showToast({ variant: "error", title: language.t("common.requestFailed") })
    }
  }

  const templateOptions = createMemo<TemplateOption[]>(() => {
    const value = editor()
    const available = new Set(value?.items.map((item) => item.key) ?? [])
    const out: TemplateOption[] = []
    for (const [groupKey, keys] of groups) {
      const groupLabel = language.t(groupKey)
      for (const key of keys) {
        if (available.size === 0 || available.has(key)) {
          out.push({ key, label: language.t(labels[key]), group: groupLabel })
        }
      }
    }
    return out
  })

  const failure = () => {
    const v = state()
    return v.status === "failed" ? v.error : undefined
  }

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.prompts.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.prompts.description")}</p>
          </div>
          <div class="settings-tab-header-actions">
            {props.headerAction}
            <Show when={editor()}>
              {(v) => (
                <>
                  <Button
                    size="small"
                    variant="ghost-muted"
                    disabled={!v().selected.custom || v().status === "saving"}
                    onClick={requestReset}
                  >
                    {language.t("settings.prompts.reset")}
                  </Button>
                  <Button
                    size="small"
                    variant="submit"
                    disabled={v().status === "saving" || !dirty() || !v().draft.trim()}
                    onClick={() => void save(false)}
                  >
                    {language.t("common.save")}
                  </Button>
                </>
              )}
            </Show>
          </div>
        </div>
      </div>

      <div class="settings-tab-body">
        <Show when={state().status === "loading"}>
          <div class="flex items-center justify-center gap-2 py-12 text-13-regular text-v2-text-text-muted">
            <Loader />
            <span>{language.t("common.loading")}</span>
          </div>
        </Show>

        <Show when={failure()}>
          {(message) => (
            <div
              role="alert"
              class="flex items-center justify-between gap-3 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3.5 py-2.5 text-13-regular text-v2-state-fg-danger"
            >
              <span>{message()}</span>
              <Button size="small" variant="outline" onClick={() => void load()}>
                {language.t("common.retry")}
              </Button>
            </div>
          )}
        </Show>

        <Show when={editor()}>
          {(v) => (
            <div class="flex flex-col gap-4">
              <SettingsList>
                <div class="flex flex-wrap items-center justify-between gap-2.5 py-3">
                  <div class="flex min-w-0 flex-1 flex-wrap items-center gap-2 sm:flex-initial sm:gap-2.5">
                    <span class="shrink-0 text-13-medium text-v2-text-text-strong">{language.t("settings.prompts.template")}</span>
                    <Select
                      appearance="base"
                      class="w-full max-w-full sm:w-56"
                      disabled={v().status === "saving"}
                      options={templateOptions()}
                      current={templateOptions().find((o) => o.key === v().selected.key)}
                      value={(o) => o.key}
                      label={(o) => o.label}
                      groupBy={(o) => o.group}
                      onSelect={(o) => o && select(o.key)}
                    />
                  </div>
                  <div class="flex flex-wrap items-center gap-2">
                    <Badge variant={v().selected.custom ? "accent" : "subtle"}>
                      {language.t(v().selected.custom ? "settings.prompts.custom" : "settings.prompts.builtin")}
                    </Badge>
                    <Show when={dirty()}>
                      <Badge variant="neutral">{language.t("settings.prompts.unsaved")}</Badge>
                    </Show>
                  </div>
                </div>
              </SettingsList>

              <Field>
                <Field.Label>{language.t("settings.prompts.text")}</Field.Label>
                <Textarea
                  class="min-h-48 font-mono text-12-regular sm:min-h-64"
                  rows={12}
                  spellcheck={false}
                  disabled={v().status === "saving"}
                  value={v().draft}
                  onInput={(e) => set(transition(v(), { type: "edit", draft: e.currentTarget.value }))}
                />
              </Field>

              <Show when={v().error}>
                <p
                  role="alert"
                  class="m-0 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
                >
                  {v().error}
                </p>
              </Show>

              <div class="flex flex-col gap-2">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <Button
                    size="small"
                    variant="ghost-muted"
                    onClick={() => setShowDefault((open) => !open)}
                  >
                    {language.t(showDefault() ? "settings.prompts.hideDefault" : "settings.prompts.showDefault")}
                  </Button>
                  <Show when={showDefault()}>
                    <Button size="small" variant="ghost-muted" onClick={() => void copyDefault()}>
                      {language.t("settings.prompts.copyDefault")}
                    </Button>
                  </Show>
                </div>
                <Show when={showDefault()}>
                  <pre class="m-0 max-h-64 overflow-y-auto whitespace-pre-wrap break-words rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3 font-mono text-12-regular text-v2-text-text-muted">
                    {v().selected.default}
                  </pre>
                </Show>
              </div>
            </div>
          )}
        </Show>
      </div>
    </>
  )
}
