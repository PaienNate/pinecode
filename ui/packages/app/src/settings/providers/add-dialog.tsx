// Provider editor dialog.
//
// Fetching and keeping are two different things. What the provider advertises
// is a pool of candidates; a model joins the user's list only when its plus is
// pressed, or when it is typed in by hand. Only the user's list feeds the model
// picker.

import { For, Show, createMemo, createSignal, onCleanup, untrack, type Component } from "solid-js"
import { createStore } from "solid-js/store"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { TextInput } from "@opencode/ui/text-input"
import { Textarea } from "@opencode/ui/textarea"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { transitionProbe, type ProbeEvent, type ProbeState } from "./probe-machine"
import { balanceDraft, balancePayload } from "./balance-form"
import { BalanceFields } from "./balance-fields"
import type { ProviderBalanceConfig } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import { showToast } from "@/shell/notifications/toast"

// The adapters the server implements. Keep in step with service/provider.
export const PROVIDER_TYPES = [
  "openai",
  "deepseek",
  "anthropic",
  "neuraldeep",
  "opencode",
  "codex",
  "devin",
  "kimi",
  "acp",
] as const

export type ProviderDraft = {
  balance?: ProviderBalanceConfig
  hasBalanceToken?: boolean
  id: string
  name: string
  displayName: string
  type: string
  baseURL: string
  hasAPIKey?: boolean
  defaultModel: string
  /** wireAPI is an openai row's wire protocol: "chat" (default) or "responses". */
  wireAPI?: string
  /** headers are the extra request headers the row's endpoint needs. */
  headers?: Record<string, string>
  /** models is the list the row already keeps, read back when editing. */
  models?: KeptModel[]
}

type Store = {
  name: string
  displayName: string
  type: string
  baseURL: string
  apiKey: string
  defaultModel: string
  wireAPI: string
  headers: string
}

function formatHeaders(headers?: Record<string, string>): string {
  return Object.entries(headers ?? {})
    .map(([name, value]) => `${name}: ${value}`)
    .join("\n")
}

function parseHeaders(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith("#")) continue
    const at = trimmed.indexOf(":")
    if (at <= 0) continue
    const name = trimmed.slice(0, at).trim()
    const value = trimmed.slice(at + 1).trim()
    if (name && value) out[name] = value
  }
  return out
}

type KeptModel = { id: string; name: string; context_window?: number }

type ModelLists = {
  kept: KeptModel[]
  manual: string
  picked: boolean
}

export const AddProviderDialog: Component<{
  onDone?: () => void
  onViewModels?: (id: string) => void
  provider?: ProviderDraft
}> = (props) => {
  const language = useLanguage()
  const { api } = useServerSDK()
  // Seed the editable stores once; a provider refresh must not replace in-progress edits.
  const initial = untrack(() => props.provider)
  const [balance, setBalance] = createStore(balanceDraft(initial?.balance))
  const dialog = useDialog()

  const editing = () => props.provider !== undefined
  const [busy, setBusy] = createSignal(false)
  const [probe, setProbe] = createSignal<ProbeState>({ type: "idle" })
  const [modelQuery, setModelQuery] = createSignal("")
  const fetching = () => probe().type === "running"
  const candidates = () => {
    const current = probe()
    return current.type === "ready" ? current.models : []
  }
  const filteredCandidates = createMemo(() => {
    const needle = modelQuery().trim().toLowerCase()
    const all = candidates()
    if (!needle) return all
    return all.filter((m) => `${m.name || ""} ${m.id}`.toLowerCase().includes(needle))
  })
  const stopProbe = (event: Extract<ProbeEvent, { type: "reset" | "dispose" }>) => {
    const previous = probe()
    setProbe(transitionProbe(previous, event))
    if (previous.type === "running") previous.request.abort()
  }
  onCleanup(() => stopProbe({ type: "dispose" }))
  const [advanced, setAdvanced] = createSignal(false)
  const [list, setList] = createStore<ModelLists>({
    kept: initial?.models ?? [],
    manual: "",
    picked: initial !== undefined,
  })
  const [draft, updateDraft] = createStore<Store>({
    name: initial?.name ?? "",
    displayName: initial?.displayName ?? "",
    type: initial?.type ?? "openai",
    baseURL: initial?.baseURL ?? "",
    apiKey: "",
    defaultModel: initial?.defaultModel ?? "",
    wireAPI: initial?.wireAPI ?? "chat",
    headers: formatHeaders(initial?.headers),
  })

  const setDraft = (key: keyof Store, value: string) => {
    if (key !== "displayName" && draft[key] !== value) stopProbe({ type: "reset" })
    updateDraft(key, value)
  }
  const needsReplacementKey = () =>
    !!props.provider?.hasAPIKey &&
    !draft.apiKey.trim() &&
    (draft.type !== props.provider.type ||
      (!!draft.baseURL.trim() && draft.baseURL.trim() !== props.provider.baseURL.trim()))

  const selection = () =>
    list.picked
      ? list.kept.map((entry) => ({ id: entry.id, name: entry.name, context_window: entry.context_window }))
      : undefined

  const keptHas = (id: string) => list.kept.some((entry) => entry.id === id)

  const keep = (entry: KeptModel) => {
    if (keptHas(entry.id)) return
    setList("kept", (kept) => [...kept, entry])
    setList("picked", true)
    if (!draft.defaultModel.trim()) updateDraft("defaultModel", entry.id)
  }

  const keepAllFiltered = () => {
    for (const model of filteredCandidates()) {
      keep({ id: model.id, name: model.name || model.id, context_window: model.context_window })
    }
  }

  const clearKept = () => {
    setList("kept", [])
    setList("picked", true)
  }

  const drop = (id: string) => {
    setList("kept", (kept) => kept.filter((entry) => entry.id !== id))
    setList("picked", true)
  }

  const addManual = () => {
    const id = list.manual.trim()
    if (!id) return
    keep({ id, name: id })
    setList("manual", "")
  }

  const save = async (): Promise<string | undefined> => {
    const existing = props.provider?.id
    const balanceInput = balancePayload(balance, true)
    if (existing) {
      await api.provider.update({
        ...balanceInput,
        providerID: existing,
        name: draft.name.trim() || undefined,
        displayName: draft.displayName.trim() || undefined,
        type: draft.type || undefined,
        apiKey: draft.apiKey.trim() || undefined,
        baseURL: draft.baseURL.trim() || undefined,
        defaultModel: draft.defaultModel.trim() || undefined,
        wireAPI: draft.type === "openai" ? draft.wireAPI : undefined,
        headers: parseHeaders(draft.headers),
        models: selection(),
      })
      return existing
    }
    const created = await api.provider.create({
      ...balanceInput,
      name: draft.name.trim(),
      displayName: draft.displayName.trim() || undefined,
      type: draft.type,
      apiKey: draft.apiKey.trim() || undefined,
      baseURL: draft.baseURL.trim() || undefined,
      defaultModel: draft.defaultModel.trim() || undefined,
      wireAPI: draft.type === "openai" ? draft.wireAPI : undefined,
      headers: parseHeaders(draft.headers),
      models: list.kept.map((entry) => ({ id: entry.id, name: entry.name, context_window: entry.context_window })),
    })
    return created?.id
  }

  const fetchModels = async () => {
    const previous = probe()
    if (busy() || !draft.name.trim() || needsReplacementKey() || previous.type === "running" || previous.type === "disposed")
      return
    const request = new AbortController()
    setProbe(transitionProbe(previous, { type: "start", request }))
    try {
      const models = await api.provider.probe(
        {
          providerID: props.provider?.id,
          name: draft.name.trim(),
          type: draft.type,
          baseURL: draft.baseURL.trim() || props.provider?.baseURL || undefined,
          apiKey: draft.apiKey.trim() || undefined,
          defaultModel: draft.defaultModel.trim() || undefined,
          wireAPI: draft.type === "openai" ? draft.wireAPI : undefined,
          headers: parseHeaders(draft.headers),
        },
        { signal: AbortSignal.any([request.signal, AbortSignal.timeout(35_000)]) },
      )
      setProbe((state) => transitionProbe(state, { type: "success", request, models: models ?? [] }))
    } catch {
      setProbe((state) => transitionProbe(state, { type: "failure", request }))
    }
  }

  const submit = async () => {
    if (busy() || fetching() || !draft.name.trim() || needsReplacementKey()) return
    setBusy(true)
    try {
      const id = await save()
      if (!id) throw new Error("Provider save returned no ID")
      dialog.close()
      showToast({
        variant: "success",
        title: language.t(editing() ? "settings.providers.custom.saved" : "settings.providers.custom.added"),
        actions: props.onViewModels
          ? [{ label: language.t("settings.providers.custom.viewModels"), onClick: () => props.onViewModels?.(id) }]
          : undefined,
      })
      props.onDone?.()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("settings.providers.custom.failed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setBusy(false)
    }
  }

  const typeOptions = createMemo(() => {
    const base = [...PROVIDER_TYPES] as string[]
    if (draft.type && !base.includes(draft.type)) base.push(draft.type)
    return base
  })

  const wireOptions = createMemo(() => [
    { value: "chat", label: language.t("settings.providers.custom.wireAPIChat") },
    { value: "responses", label: language.t("settings.providers.custom.wireAPIResponses") },
  ])

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t(editing() ? "settings.providers.custom.edit" : "settings.providers.custom.add")}
          description={language.t("settings.providers.custom.description")}
        />
      </DialogHeader>

      <DialogBody class="min-h-0 flex-1 overflow-hidden px-3 pb-3">
        <div class="flex max-h-[70vh] min-h-[320px] flex-col gap-4 overflow-y-auto px-1 pt-1" data-scrollable>
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.idHint")}>
                {language.t("settings.providers.custom.id")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                placeholder="openai"
                autocomplete="off"
                spellcheck={false}
                value={draft.name}
                onInput={(event) => setDraft("name", event.currentTarget.value)}
              />
            </Field>

            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.displayNameHint")}>
                {language.t("settings.providers.custom.displayName")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                autocomplete="off"
                value={draft.displayName}
                onInput={(event) => setDraft("displayName", event.currentTarget.value)}
              />
            </Field>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.typeHint")}>
                {language.t("settings.providers.custom.type")}
              </Field.Label>
              <Select
                class="!w-full min-w-0"
                appearance="base"
                options={typeOptions()}
                current={draft.type}
                value={(x) => x}
                label={(x) => x}
                onSelect={(value) => value && setDraft("type", value)}
              />
            </Field>

            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.baseURLHint")}>
                {language.t("settings.providers.custom.baseURL")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                placeholder="https://api.openai.com/v1"
                autocomplete="off"
                spellcheck={false}
                value={draft.baseURL}
                onInput={(event) => setDraft("baseURL", event.currentTarget.value)}
              />
            </Field>
          </div>

          <Field>
            <Field.Label tooltip={language.t("settings.providers.custom.apiKeyHint")}>
              {language.t("settings.providers.custom.apiKey")}
            </Field.Label>
            <TextInput
              class="!w-full min-w-0"
              type="password"
              invalid={needsReplacementKey()}
              placeholder={language.t(
                props.provider?.hasAPIKey
                  ? "settings.providers.custom.keyUnchanged"
                  : "settings.providers.custom.apiKeyPlaceholder",
              )}
              autocomplete="off"
              value={draft.apiKey}
              onInput={(event) => setDraft("apiKey", event.currentTarget.value)}
            />
          </Field>

          <Show when={needsReplacementKey()}>
            <p
              role="alert"
              class="m-0 rounded-md border-[0.5px] border-v2-state-border-warning bg-v2-background-bg-layer-01 px-3 py-2 text-12-regular text-v2-state-fg-warning"
            >
              {language.t("settings.providers.custom.replaceKey")}
            </p>
          </Show>

          <Show when={draft.type === "openai" || draft.type === "deepseek"}>
            <BalanceFields draft={balance} set={setBalance} hasToken={props.provider?.hasBalanceToken} />
          </Show>

          <div class="flex flex-col gap-3">
            <button
              type="button"
              class="flex w-fit items-center gap-1.5 text-12-medium text-v2-text-text-muted hover:text-v2-text-text-base"
              aria-expanded={advanced()}
              onClick={() => setAdvanced((value) => !value)}
            >
              <Icon name={advanced() ? "chevron-down" : "chevron-right"} size="small" />
              <span>{language.t("settings.providers.custom.advanced")}</span>
            </button>
            <Show when={advanced()}>
              <div class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5">
                <Field>
                  <Field.Label tooltip={language.t("settings.providers.custom.defaultModelHint")}>
                    {language.t("settings.providers.custom.defaultModel")}
                  </Field.Label>
                  <TextInput
                    autocomplete="off"
                    spellcheck={false}
                    value={draft.defaultModel}
                    onInput={(event) => setDraft("defaultModel", event.currentTarget.value)}
                  />
                </Field>
                <Show when={draft.type === "openai"}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.custom.wireAPIHint")}>
                      {language.t("settings.providers.custom.wireAPI")}
                    </Field.Label>
                    <Select
                      appearance="base"
                      options={wireOptions()}
                      current={wireOptions().find((o) => o.value === draft.wireAPI) ?? wireOptions()[0]}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && setDraft("wireAPI", o.value)}
                    />
                  </Field>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.custom.headersHint")}>
                      {language.t("settings.providers.custom.headers")}
                    </Field.Label>
                    <Textarea
                      class="font-mono text-12-regular"
                      rows={3}
                      autocomplete="off"
                      spellcheck={false}
                      placeholder="x-openai-actor-authorization: local-image-extension"
                      value={draft.headers}
                      onInput={(event) => setDraft("headers", event.currentTarget.value)}
                    />
                  </Field>
                </Show>
              </div>
            </Show>
          </div>

          <div class="flex flex-col gap-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-col gap-0.5">
                <h3 class="m-0 text-13-medium text-v2-text-text-strong">{language.t("settings.providers.custom.models")}</h3>
                <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.providers.custom.modelsHint")}</p>
              </div>
              <Button
                size="small"
                variant="outline"
                disabled={busy() || fetching() || !draft.name.trim() || needsReplacementKey()}
                onClick={() => void fetchModels()}
              >
                {language.t("settings.providers.custom.fetchModels")}
              </Button>
            </div>

            <Show when={candidates().length > 0}>
              <div class="flex flex-wrap items-center gap-2">
                <TextInput
                  appearance="small"
                  class="min-w-[160px] flex-1"
                  placeholder={language.t("settings.providers.custom.filterModels")}
                  value={modelQuery()}
                  onInput={(e) => setModelQuery(e.currentTarget.value)}
                />
                <Button size="small" variant="ghost-muted" onClick={keepAllFiltered}>
                  {language.t("settings.providers.custom.selectAll")}
                </Button>
                <Show when={list.kept.length > 0}>
                  <Button size="small" variant="ghost-muted" onClick={clearKept}>
                    {language.t("settings.providers.custom.clearAll")}
                  </Button>
                </Show>
              </div>
            </Show>

            <div
              class="max-h-52 min-h-10 overflow-y-auto rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 py-1"
              data-scrollable
            >
              <Show
                when={!fetching()}
                fallback={
                  <div role="status" class="flex items-center gap-2 px-3 py-2 text-12-regular text-v2-text-text-muted">
                    <Loader />
                    <span>{language.t("settings.providers.custom.fetching")}</span>
                  </div>
                }
              >
                <Show
                  when={filteredCandidates().length > 0}
                  fallback={
                    <span role="status" class="block px-3 py-2 text-12-regular text-v2-text-text-muted">
                      {probe().type === "failed"
                        ? language.t("settings.providers.custom.probeFailed")
                        : probe().type === "ready"
                          ? language.t("settings.providers.custom.noModels")
                          : language.t("settings.providers.custom.modelsIdle")}
                    </span>
                  }
                >
                  <For each={filteredCandidates()}>
                    {(model) => (
                      <div class="flex items-center gap-2 px-2.5 py-1 hover:bg-v2-overlay-simple-overlay-hover">
                        <span class="min-w-0 flex-1 truncate text-13-regular">{model.name || model.id}</span>
                        <IconButton
                          variant={keptHas(model.id) ? "ghost" : "ghost-muted"}
                          size="small"
                          aria-label={
                            keptHas(model.id)
                              ? language.t("settings.providers.custom.remove")
                              : language.t("settings.providers.custom.keepModel")
                          }
                          icon={<Icon name={keptHas(model.id) ? "check" : "plus"} size="small" />}
                          onClick={() =>
                            keptHas(model.id)
                              ? drop(model.id)
                              : keep({ id: model.id, name: model.name || model.id, context_window: model.context_window })
                          }
                        />
                      </div>
                    )}
                  </For>
                </Show>
              </Show>
            </div>

            <div class="flex flex-col gap-1.5">
              <span class="text-12-regular text-v2-text-text-muted">
                {language.t("settings.providers.custom.keptModels")} ({list.kept.length})
              </span>
              <Show
                when={list.kept.length > 0}
                fallback={
                  <span class="text-12-regular text-v2-text-text-muted">
                    {language.t("settings.providers.custom.keptEmpty")}
                  </span>
                }
              >
                <div class="flex flex-wrap gap-1.5">
                  <For each={list.kept}>
                    {(entry) => (
                      <span class="inline-flex max-w-full items-center gap-1 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 py-0.5 text-12-regular">
                        <span class="min-w-0 truncate" title={entry.name}>
                          {entry.name}
                        </span>
                        <button
                          type="button"
                          class="inline-flex items-center text-v2-text-text-muted transition-colors hover:text-v2-text-text-base"
                          aria-label={language.t("settings.providers.custom.remove")}
                          onClick={() => drop(entry.id)}
                        >
                          <Icon name="close" size="small" />
                        </button>
                      </span>
                    )}
                  </For>
                </div>
              </Show>
            </div>

            <div class="flex items-center gap-2">
              <TextInput
                class="min-w-0 flex-1"
                placeholder={language.t("settings.providers.custom.modelIDPlaceholder")}
                autocomplete="off"
                spellcheck={false}
                value={list.manual}
                onInput={(event) => setList("manual", event.currentTarget.value)}
                onKeyDown={(event) => {
                  if (event.key !== "Enter") return
                  event.preventDefault()
                  addManual()
                }}
              />
              <Button variant="outline" disabled={!list.manual.trim()} onClick={addManual}>
                {language.t("settings.providers.custom.keepModel")}
              </Button>
            </div>
          </div>
        </div>
      </DialogBody>

      <DialogFooter>
        <Button variant="ghost-muted" disabled={busy()} onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button
          variant="submit"
          disabled={busy() || fetching() || !draft.name.trim() || needsReplacementKey()}
          onClick={() => void submit()}
        >
          {editing() ? language.t("common.save") : language.t("settings.providers.custom.add")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

export default AddProviderDialog
