// Provider editor dialog.
//
// Laid out the way coddy's provider settings read: one labelled field per row
// with an info marker, an advanced section folded away, and the model list
// fetched from the provider rather than typed. The fields are coddy's provider
// row; the dialog shell is the one the settings screens already use.
//
// Fetching and keeping are two different things. What the provider advertises
// is a pool of candidates; a model joins the user's list only when its plus is
// pressed, or when it is typed in by hand. Only the user's list feeds the model
// picker.

import { For, Show, createSignal, type Component } from "solid-js"
import { createStore } from "solid-js/store"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { balanceApi } from "@/balance/api"
import { useServerSDK } from "@/runtime/server/client"
import { usePlatform } from "@/runtime/platform/platform"
import { balanceDraft, balancePayload } from "./balance-form"
import { BalanceFields } from "./balance-fields"
import type { ProviderBalanceConfig } from "@opencode/client/heyapi"
import type { ModelInfo } from "@opencode/client/heyapi"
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
  apiKey?: string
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
  // wireAPI and headers hold the editor's own spelling: one select value and
  // the header lines as typed, parsed on save so a half-typed line is dropped
  // rather than sent as a broken header.
  wireAPI: string
  headers: string
}

// formatHeaders renders a row's headers as one "name: value" line each.
function formatHeaders(headers?: Record<string, string>): string {
  return Object.entries(headers ?? {})
    .map(([name, value]) => `${name}: ${value}`)
    .join("\n")
}

// parseHeaders reads the editor's lines back into the object the API takes. A
// line without a colon or without a value is skipped: it is a typo in progress,
// not a header.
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

// KeptModel is one model the user chose to keep.
type KeptModel = { id: string; name: string }

type ModelLists = {
  /** available is what the provider advertises, refilled by the ⟳ button. */
  available: ModelInfo[]
  /** kept is the user's own list, the one the model picker offers. */
  kept: KeptModel[]
  /** manual is the model id being typed for a provider that does not list it. */
  manual: string
  /**
   * picked is set once kept came from the server or the user edited it, so a
   * save never overwrites the stored selection with a list never read.
   */
  picked: boolean
}

// Info marker: a small circle with the explanation on hover, as in coddy.
const Info: Component<{ hint: string }> = (props) => (
  <span class="cursor-help text-11-regular text-v2-text-text-muted" title={props.hint}>
    ⓘ
  </span>
)

export const AddProviderDialog: Component<{ onDone?: () => void; provider?: ProviderDraft }> = (props) => {
  const language = useLanguage()
  const sdk = useServerSDK()
  const platform = usePlatform()
  const api = () => balanceApi(sdk, platform.fetch)
  const [balance, setBalance] = createStore(balanceDraft(props.provider?.balance))
  const dialog = useDialog()

  const editing = () => props.provider !== undefined
  const [busy, setBusy] = createSignal(false)
  const [fetching, setFetching] = createSignal(false)
  const [fetched, setFetched] = createSignal(false)
  const [advanced, setAdvanced] = createSignal(false)
  const [list, setList] = createStore<ModelLists>({
    available: [],
    kept: props.provider?.models ?? [],
    manual: "",
    // Editing comes with the row's own list, so a save may write it back.
    picked: props.provider !== undefined,
  })
  const [draft, setDraft] = createStore<Store>({
    name: props.provider?.name ?? "",
    displayName: props.provider?.displayName ?? "",
    type: props.provider?.type ?? "openai",
    baseURL: props.provider?.baseURL ?? "",
    apiKey: props.provider?.apiKey ?? "",
    defaultModel: props.provider?.defaultModel ?? "",
    wireAPI: props.provider?.wireAPI ?? "chat",
    headers: formatHeaders(props.provider?.headers),
  })

  // The provider row is created once, so fixing a key and retrying refreshes the
  // same row instead of adding another.
  const [savedID, setSavedID] = createSignal<string | undefined>(props.provider?.id)

  // selection is the user's list, sent only once it is authoritative.
  const selection = () =>
    list.picked ? list.kept.map((entry) => ({ id: entry.id, name: entry.name })) : undefined

  const keptHas = (id: string) => list.kept.some((entry) => entry.id === id)

  // keep adds a model to the user's list; the default model follows the first
  // one so a provider with a single model needs no other choice.
  const keep = (entry: KeptModel) => {
    if (keptHas(entry.id)) return
    setList("kept", (kept) => [...kept, entry])
    setList("picked", true)
    if (!draft.defaultModel.trim()) setDraft("defaultModel", entry.id)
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

  const save = async (submitBalance = true): Promise<string | undefined> => {
    const balanceInput = balancePayload(balance, submitBalance)
    // The row may already exist from a ⟳ press, so the id decides, not the mode.
    const existing = editing() ? props.provider!.id : savedID()
    if (existing) {
      await api().provider.update({
        ...balanceInput,
        providerID: existing,
        name: draft.name.trim() || undefined,
        displayName: draft.displayName.trim() || undefined,
        type: draft.type || undefined,
        apiKey: draft.apiKey.trim() || undefined,
        baseURL: draft.baseURL.trim() || undefined,
        defaultModel: draft.defaultModel.trim() || undefined,
        // Only an openai row speaks a wire protocol; on any other type the
        // server drops the setting rather than storing a value nothing reads.
        wireAPI: draft.type === "openai" ? draft.wireAPI : undefined,
        // Sent every time: the server keeps the stored headers only when the
        // member is absent, and an emptied editor has to clear them.
        headers: parseHeaders(draft.headers),
        // Only when the dialog holds an authoritative list; a row it never read
        // must keep the selection the server already has.
        models: selection(),
      })
      return existing
    }
    const created = await api().provider.create({
      ...balanceInput,
      name: draft.name.trim(),
      displayName: draft.displayName.trim() || undefined,
      type: draft.type,
      apiKey: draft.apiKey.trim() || undefined,
      baseURL: draft.baseURL.trim() || undefined,
      defaultModel: draft.defaultModel.trim() || undefined,
      wireAPI: draft.type === "openai" ? draft.wireAPI : undefined,
      headers: parseHeaders(draft.headers),
      // A new row starts from exactly what the user picked; sending the empty
      // list is what keeps the server from falling back to everything the
      // provider advertises.
      models: list.kept.map((entry) => ({ id: entry.id, name: entry.name })),
    })
    // provider.create answers with the row itself, not the {data} envelope the
    // list endpoint uses, so the id is on the row.
    const id = created?.id
    setSavedID(id)
    return id
  }

  // fetchModels saves the row (the server asks the provider on create) and reads
  // the advertised listing back as candidates.
  const fetchModels = async () => {
    if (!draft.name.trim()) return
    setFetching(true)
    try {
      const id = await save(false)
      if (!id) return
      const advertised = (await api().provider.models({ providerID: id })) ?? []
      setList("available", advertised)
      setFetched(true)
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("settings.providers.custom.modelsFailed"),
        description: String(error),
      })
    } finally {
      setFetching(false)
    }
  }

  const submit = async () => {
    if (!draft.name.trim()) return
    setBusy(true)
    try {
      await save()
      dialog.close()
      showToast({
        variant: "success",
        title: language.t(editing() ? "settings.providers.custom.saved" : "settings.providers.custom.added"),
      })
      props.onDone?.()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("settings.providers.custom.failed"),
        description: String(error),
      })
    } finally {
      setBusy(false)
    }
  }

  return (
    // large + fit: the form needs room for six rows and a model list, and the
    // height follows the content up to that size instead of a fixed short box.
    <Dialog size="large" fit>
      <DialogHeader hideClose />

      <DialogBody class="min-h-0 flex-1 overflow-hidden px-3 pb-3">
        <div class="flex max-h-[70vh] min-h-[320px] flex-col gap-4 overflow-y-auto px-1 pt-1">
          <h3 class="text-[13px] font-[600] leading-5">{language.t("settings.providers.custom.section")}</h3>

          <label class="flex flex-col gap-1">
            <span class="flex items-center gap-1 text-[13px] leading-5">
              {language.t("settings.providers.custom.id")}
              <Info hint={language.t("settings.providers.custom.idHint")} />
            </span>
            <input
              class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              placeholder="openai"
              autocomplete="off"
              spellcheck={false}
              value={draft.name}
              onInput={(event) => setDraft("name", event.currentTarget.value)}
            />
          </label>

          <label class="flex flex-col gap-1">
            <span class="flex items-center gap-1 text-[13px] leading-5">
              {language.t("settings.providers.custom.displayName")}
              <Info hint={language.t("settings.providers.custom.displayNameHint")} />
            </span>
            <input
              class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              autocomplete="off"
              value={draft.displayName}
              onInput={(event) => setDraft("displayName", event.currentTarget.value)}
            />
          </label>

          <label class="flex flex-col gap-1">
            <span class="flex items-center gap-1 text-[13px] leading-5">
              {language.t("settings.providers.custom.type")}
              <Info hint={language.t("settings.providers.custom.typeHint")} />
            </span>
            <select
              class="w-full appearance-none rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              value={draft.type}
              onChange={(event) => setDraft("type", event.currentTarget.value)}
            >
              <For each={PROVIDER_TYPES}>{(type) => <option value={type}>{type}</option>}</For>
            </select>
          </label>

          <label class="flex flex-col gap-1">
            <span class="flex items-center gap-1 text-[13px] leading-5">
              {language.t("settings.providers.custom.baseURL")}
              <Info hint={language.t("settings.providers.custom.baseURLHint")} />
            </span>
            <input
              class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              placeholder="https://api.openai.com/v1"
              autocomplete="off"
              spellcheck={false}
              value={draft.baseURL}
              onInput={(event) => setDraft("baseURL", event.currentTarget.value)}
            />
          </label>

          <label class="flex flex-col gap-1">
            <span class="flex items-center gap-1 text-[13px] leading-5">
              {language.t("settings.providers.custom.apiKey")}
              <Info hint={language.t("settings.providers.custom.apiKeyHint")} />
            </span>
            <input
              type="password"
              class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              placeholder={language.t("settings.providers.custom.apiKeyPlaceholder")}
              autocomplete="off"
              value={draft.apiKey}
              onInput={(event) => setDraft("apiKey", event.currentTarget.value)}
            />
          </label>

          <Show when={draft.type === "openai" || draft.type === "deepseek"}>
            <BalanceFields draft={balance} set={setBalance} hasToken={props.provider?.hasBalanceToken} />
          </Show>

          <div class="flex flex-col gap-2">
            <button
              type="button"
              class="flex items-center gap-1 text-[13px] leading-5 text-v2-text-text-muted"
              aria-expanded={advanced()}
              onClick={() => setAdvanced((value) => !value)}
            >
              <span classList={{ "inline-block transition-transform": true, "rotate-90": advanced() }}>›</span>
              {language.t("settings.providers.custom.advanced")}
            </button>
            <Show when={advanced()}>
              <label class="flex flex-col gap-1">
                <span class="flex items-center gap-1 text-[13px] leading-5">
                  {language.t("settings.providers.custom.defaultModel")}
                  <Info hint={language.t("settings.providers.custom.defaultModelHint")} />
                </span>
                <input
                  class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
                  autocomplete="off"
                  spellcheck={false}
                  value={draft.defaultModel}
                  onInput={(event) => setDraft("defaultModel", event.currentTarget.value)}
                />
              </label>
              <Show when={draft.type === "openai"}>
                <label class="flex flex-col gap-1">
                  <span class="flex items-center gap-1 text-[13px] leading-5">
                    {language.t("settings.providers.custom.wireAPI")}
                    <Info hint={language.t("settings.providers.custom.wireAPIHint")} />
                  </span>
                  <select
                    class="w-full appearance-none rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
                    value={draft.wireAPI}
                    onChange={(event) => setDraft("wireAPI", event.currentTarget.value)}
                  >
                    <option value="chat">{language.t("settings.providers.custom.wireAPIChat")}</option>
                    <option value="responses">{language.t("settings.providers.custom.wireAPIResponses")}</option>
                  </select>
                </label>
                <label class="flex flex-col gap-1">
                  <span class="flex items-center gap-1 text-[13px] leading-5">
                    {language.t("settings.providers.custom.headers")}
                    <Info hint={language.t("settings.providers.custom.headersHint")} />
                  </span>
                  <textarea
                    class="min-h-[4.5rem] w-full resize-y rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 font-mono text-[12px] leading-5 outline-none focus:border-v2-border-border-focus"
                    rows={3}
                    autocomplete="off"
                    spellcheck={false}
                    placeholder="x-openai-actor-authorization: local-image-extension"
                    value={draft.headers}
                    onInput={(event) => setDraft("headers", event.currentTarget.value)}
                  />
                </label>
              </Show>
            </Show>
          </div>

          <div class="flex flex-col gap-2">
            <div class="flex items-center gap-2">
              <span class="text-[13px] leading-5">{language.t("settings.providers.custom.models")}</span>
              <Info hint={language.t("settings.providers.custom.modelsHint")} />
              <button
                type="button"
                class="text-v2-text-text-muted transition-colors hover:text-v2-text-text-base"
                title={language.t("settings.providers.custom.fetchModels")}
                disabled={fetching() || !draft.name.trim()}
                onClick={() => void fetchModels()}
              >
                ⟳
              </button>
            </div>

            {/* Candidates: everything the provider advertises. A row joins the
                user's list only through its plus. */}
            <div
              class="max-h-52 min-h-9 overflow-y-auto rounded-md border border-v2-border-border-base bg-v2-background-bg-muted py-1"
              data-scrollable
            >
              <Show
                when={!fetching()}
                fallback={
                  <span class="block px-3 py-1 text-[13px] leading-5 text-v2-text-text-muted">
                    {language.t("settings.providers.custom.fetching")}
                  </span>
                }
              >
                <Show
                  when={list.available.length > 0}
                  fallback={
                    <span class="block px-3 py-1 text-[13px] leading-5 text-v2-text-text-muted">
                      {fetched()
                        ? language.t("settings.providers.custom.noModels")
                        : language.t("settings.providers.custom.modelsIdle")}
                    </span>
                  }
                >
                  <For each={list.available}>
                    {(model) => (
                      <div class="flex items-center gap-2 px-2 py-0.5 hover:bg-v2-background-bg-base">
                        <span class="min-w-0 flex-1 truncate text-[13px] leading-5">{model.name || model.modelID}</span>
                        <button
                          type="button"
                          classList={{
                            "flex h-6 w-6 shrink-0 items-center justify-center rounded text-[13px] leading-5": true,
                            "text-v2-text-text-muted hover:bg-v2-background-bg-base hover:text-v2-text-text-base":
                              !keptHas(model.modelID),
                            "text-v2-text-text-base": keptHas(model.modelID),
                          }}
                          title={
                            keptHas(model.modelID)
                              ? language.t("settings.providers.custom.remove")
                              : language.t("settings.providers.custom.keepModel")
                          }
                          onClick={() =>
                            keptHas(model.modelID)
                              ? drop(model.modelID)
                              : keep({ id: model.modelID, name: model.name || model.modelID })
                          }
                        >
                          {keptHas(model.modelID) ? "✓" : "+"}
                        </button>
                      </div>
                    )}
                  </For>
                </Show>
              </Show>
            </div>

            {/* The user's list: what the model picker offers after saving. */}
            <div class="flex flex-col gap-1">
              <span class="text-[12px] leading-4 text-v2-text-text-muted">
                {language.t("settings.providers.custom.keptModels")}
              </span>
              <Show
                when={list.kept.length > 0}
                fallback={
                  <span class="text-[12px] leading-4 text-v2-text-text-muted">
                    {language.t("settings.providers.custom.keptEmpty")}
                  </span>
                }
              >
                <div class="flex flex-wrap gap-1">
                  <For each={list.kept}>
                    {(entry) => (
                      <span class="flex items-center gap-1 rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-2 py-0.5 text-[13px] leading-5">
                        {entry.name}
                        <button
                          type="button"
                          class="text-v2-text-text-muted transition-colors hover:text-v2-text-text-base"
                          title={language.t("settings.providers.custom.remove")}
                          onClick={() => drop(entry.id)}
                        >
                          ✕
                        </button>
                      </span>
                    )}
                  </For>
                </div>
              </Show>
            </div>

            {/* Manual: a model the provider does not advertise, added by hand. */}
            <div class="flex items-center gap-2">
              <input
                class="min-w-0 flex-1 rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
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
        <Button variant="submit" disabled={busy() || !draft.name.trim()} onClick={() => void submit()}>
          {editing() ? language.t("common.save") : language.t("settings.providers.custom.add")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

export default AddProviderDialog
