// Provider editor dialog.
//
// Supports every provider adapter implemented by the server (OpenAI, Anthropic,
// DeepSeek, OpenAI-compatible, Codex, Kimi, NeuralDeep, OpenCode, Devin, ACP),
// showing the exact configuration fields and sign-in flow each adapter uses.
//
// Fetching and keeping are two different things. What the provider advertises
// is a pool of candidates; a model joins the user's list only when its plus is
// pressed, or when it is typed in by hand. Only the user's list feeds the model
// picker.

import { For, Show, createMemo, createSignal, onCleanup, onMount, untrack, type Component } from "solid-js"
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
import type {
  ProviderAcpConfig,
  ProviderAcpModeOption,
  ProviderBalanceConfig,
  ProviderClientPreset,
  ProviderLocalServer,
} from "@opencode/client/heyapi"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { useLanguage } from "@/runtime/i18n/language"
import { showToast } from "@/shell/notifications/toast"
import { transitionProbe, type ProbeEvent, type ProbeState } from "./probe-machine"
import { balanceDraft, balancePayload } from "./balance-form"
import { BalanceFields } from "./balance-fields"
import { ProxyFields } from "./proxy-fields"
import { AcpFields } from "./acp-fields"
import { ProviderAuthField } from "./auth-field"
import {
  NEURALDEEP_API_BASE_OPTIONS,
  OPENCODE_API_BASE_OPTIONS,
  PROVIDER_PRESETS,
  acpDraftFromConfig,
  acpPayloadFromDraft,
  defaultBaseURLPlaceholder,
  matchCanonicalBaseURL,
  nextAvailableSlug,
  providerAPIKeyEnvVar,
  providerCapabilities,
  type ProviderPreset,
  type ProviderPresetId,
} from "./presets"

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
  mode?: string
  region?: string
  kimiIdentity?: string
  baseURL: string
  hasAPIKey?: boolean
  apiKeyCommand?: string
  userAgent?: string
  /** clientPreset is the simulated client fingerprint of an openai/deepseek row. */
  clientPreset?: string
  proxy?: string
  timeoutMS?: number
  acp?: ProviderAcpConfig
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
  mode: string
  region: string
  kimiIdentity: string
  baseURL: string
  apiKey: string
  apiKeyCommand: string
  userAgent: string
  clientPreset: string
  proxy: string
  timeoutMS: string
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

type KeptModel = {
  id: string
  name: string
  context_window?: number
  reasoning_levels?: string[]
  default_reasoning?: string
  benchmark?: {
    intelligence?: number
    coding?: number
    summary?: string
    source?: string
  }
  plan?: {
    plan: string
    eligible: boolean
    monthlyCredits?: string
    free?: boolean
  }
}

type ModelLists = {
  kept: KeptModel[]
  manual: string
  picked: boolean
}

export const AddProviderDialog: Component<{
  onDone?: () => void
  onViewModels?: (id: string) => void
  provider?: ProviderDraft
  existingSlugs?: readonly string[]
}> = (props) => {
  const language = useLanguage()
  const { api } = useServerSDK()
  // Seed the editable stores once; a provider refresh must not replace in-progress edits.
  const initial = untrack(() => props.provider)
  const initialSlugs = untrack(() => props.existingSlugs ?? [])
  const [balance, setBalance] = createStore(balanceDraft(initial?.balance))
  const [acp, setAcp] = createStore(acpDraftFromConfig(initial?.acp))
  const dialog = useDialog()

  const editing = () => props.provider !== undefined
  const [selectedPreset, setSelectedPreset] = createSignal<ProviderPresetId>(
    initial ? ((initial.type as ProviderPresetId) ?? "openai") : "openai",
  )
  const [slugCustomized, setSlugCustomized] = createSignal(initial !== undefined)
  const [busy, setBusy] = createSignal(false)
  const [probe, setProbe] = createSignal<ProbeState>({ type: "idle" })
  const [acpModes, setAcpModes] = createSignal<ProviderAcpModeOption[]>([])
  const [acpAuthMethods, setAcpAuthMethods] = createSignal<string[]>([])
  const [localScanning, setLocalScanning] = createSignal(false)
  const [localScanned, setLocalScanned] = createSignal(false)
  const [localServers, setLocalServers] = createSignal<ProviderLocalServer[]>([])
  const [modelQuery, setModelQuery] = createSignal("")
  const [modelSortByIntel, setModelSortByIntel] = createSignal(false)
  const [modelPlanEligibleOnly, setModelPlanEligibleOnly] = createSignal(false)
  // The simulated client fingerprints are server data (internal/clientpreset):
  // fetched once when the dialog opens, never hard-coded here, so adding a
  // preset in Go is enough to make it appear in the picker.
  const [clientPresets, setClientPresets] = createSignal<ProviderClientPreset[]>([])
  onMount(() => {
    void api.provider.client
      .presets()
      .then((body) => setClientPresets(body?.data ?? []))
      .catch(() => {})
  })
  const fetching = () => probe().type === "running"
  const candidates = () => {
    const current = probe()
    return current.type === "ready" ? current.models : []
  }
  const candidatesHasPlan = createMemo(() => candidates().some((m) => m.plan !== undefined))
  const filteredCandidates = createMemo(() => {
    const needle = modelQuery().trim().toLowerCase()
    const eligibleOnly = modelPlanEligibleOnly()
    const sortByIntel = modelSortByIntel()
    let items = candidates()
    if (eligibleOnly) {
      items = items.filter((m) => m.plan?.eligible !== false)
    }
    if (needle) {
      items = items.filter((m) => `${m.name || ""} ${m.id}`.toLowerCase().includes(needle))
    }
    if (sortByIntel) {
      items = items.toSorted((a, b) => {
        const aIneligible = a.plan?.eligible === false ? 1 : 0
        const bIneligible = b.plan?.eligible === false ? 1 : 0
        if (aIneligible !== bIneligible) return aIneligible - bIneligible
        const aScore = a.benchmark?.intelligence ?? -1
        const bScore = b.benchmark?.intelligence ?? -1
        if (aScore !== bScore) return bScore - aScore
        return (a.name || a.id).localeCompare(b.name || b.id)
      })
    }
    return items
  })
  const stopProbe = (event: Extract<ProbeEvent, { type: "reset" | "dispose" }>) => {
    const previous = probe()
    setProbe(transitionProbe(previous, event))
    if (previous.type === "running") previous.request.abort()
  }
  onCleanup(() => stopProbe({ type: "dispose" }))

  const [advanced, setAdvanced] = createSignal(
    Boolean(
      initial?.apiKeyCommand ||
        initial?.userAgent ||
        initial?.clientPreset ||
        initial?.proxy ||
        initial?.timeoutMS ||
        (initial?.wireAPI && initial.wireAPI !== "chat") ||
        (initial?.headers && Object.keys(initial.headers).length > 0),
    ),
  )
  const [list, setList] = createStore<ModelLists>({
    kept: initial?.models ?? [],
    manual: "",
    picked: initial !== undefined,
  })
  const [draft, updateDraft] = createStore<Store>({
    name: initial?.name ?? nextAvailableSlug("openai", initialSlugs),
    displayName: initial?.displayName ?? "",
    type: initial?.type ?? "openai",
    mode: initial?.mode ?? "subscription",
    region: initial?.region ?? "global",
    kimiIdentity: initial?.kimiIdentity ?? "",
    baseURL: initial?.baseURL ?? "",
    apiKey: "",
    apiKeyCommand: initial?.apiKeyCommand ?? "",
    userAgent: initial?.userAgent ?? "",
    clientPreset: initial?.clientPreset ?? "",
    proxy: initial?.proxy ?? "",
    timeoutMS: initial?.timeoutMS ? String(initial.timeoutMS) : "",
    defaultModel: initial?.defaultModel ?? "",
    wireAPI: initial?.wireAPI ?? "chat",
    headers: formatHeaders(initial?.headers),
  })

  const caps = createMemo(() => providerCapabilities(draft.type, draft.mode))

  const effectiveSlug = createMemo(
    () => draft.name.trim() || nextAvailableSlug(draft.type, props.existingSlugs ?? initialSlugs),
  )

  const setDraft = (key: keyof Store, value: string) => {
    if (key !== "displayName" && draft[key] !== value) stopProbe({ type: "reset" })
    updateDraft(key, value)
  }

  const applyTypeDefaults = (nextType: string) => {
    setDraft("type", nextType)
    if (!editing() && !slugCustomized()) {
      updateDraft("name", nextAvailableSlug(nextType, props.existingSlugs ?? initialSlugs))
    }
    if (nextType === "neuraldeep") {
      if (!matchCanonicalBaseURL(draft.baseURL, NEURALDEEP_API_BASE_OPTIONS)) {
        updateDraft("baseURL", NEURALDEEP_API_BASE_OPTIONS[0].value)
      }
    } else if (nextType === "opencode") {
      if (!matchCanonicalBaseURL(draft.baseURL, OPENCODE_API_BASE_OPTIONS)) {
        updateDraft("baseURL", OPENCODE_API_BASE_OPTIONS[0].value)
      }
    } else if (nextType === "kimi") {
      if (!draft.mode) updateDraft("mode", "subscription")
      if (!draft.region) updateDraft("region", "global")
    }
  }

  const applyPreset = (preset: ProviderPreset) => {
    stopProbe({ type: "reset" })
    setSelectedPreset(preset.id)
    updateDraft({
      ...(slugCustomized()
        ? {}
        : { name: nextAvailableSlug(preset.providerName, props.existingSlugs ?? initialSlugs) }),
      type: preset.providerType,
      baseURL: preset.baseURL ?? "",
      mode: preset.mode ?? "subscription",
      region: preset.region ?? "global",
      apiKey: "",
      wireAPI: "chat",
      headers: "",
      defaultModel: "",
    })
  }

  const scanLocalServers = async () => {
    if (localScanning()) return
    setLocalScanning(true)
    try {
      const res = await api.provider.local.detect()
      setLocalServers(res?.servers ?? [])
      setLocalScanned(true)
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setLocalScanning(false)
    }
  }

  const applyLocalServer = (server: ProviderLocalServer) => {
    stopProbe({ type: "reset" })
    const slugBase = server.name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "local"
    setSelectedPreset("compatible")
    updateDraft({
      ...(slugCustomized() ? {} : { name: nextAvailableSlug(slugBase, props.existingSlugs ?? initialSlugs) }),
      displayName: server.name,
      type: "openai",
      baseURL: server.baseURL,
      apiKey: slugBase,
      wireAPI: "chat",
      headers: "",
      defaultModel: server.suggestedModel || server.models[0] || "",
    })
    const entries: KeptModel[] = server.models.map((id) => ({ id, name: id }))
    setList({ kept: entries, picked: true })
    showToast({
      variant: "success",
      title: language.t("settings.providers.local.applied", {
        name: server.name,
        count: server.models.length,
      }),
    })
  }

  const effectiveBaseURL = createMemo(() => {
    const options = caps().baseURLOptions
    if (options) {
      return matchCanonicalBaseURL(draft.baseURL, options) || options[0].value
    }
    return draft.baseURL.trim()
  })

  const needsReplacementKey = () =>
    caps().hasAPIKey &&
    !!props.provider?.hasAPIKey &&
    !draft.apiKey.trim() &&
    (draft.type !== props.provider.type ||
      (!!effectiveBaseURL() && effectiveBaseURL() !== props.provider.baseURL.trim()))

  const acpCommandMissing = () => caps().hasACP && !acp.command.trim()

  const canProbeOrSave = () =>
    !busy() && !fetching() && !needsReplacementKey() && !acpCommandMissing()

  const parsedTimeoutMS = () => {
    const raw = draft.timeoutMS.trim()
    if (!raw) return 0
    const parsed = Number.parseInt(raw, 10)
    return Number.isFinite(parsed) && parsed >= 0 ? parsed : 0
  }

  const selection = () =>
    list.picked
      ? list.kept.map((entry) => ({
          id: entry.id,
          name: entry.name,
          context_window: entry.context_window,
          reasoning_levels: entry.reasoning_levels,
          default_reasoning: entry.default_reasoning,
        }))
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
      keep({
        id: model.id,
        name: model.name || model.id,
        context_window: model.context_window,
        reasoning_levels: model.reasoning_levels,
        default_reasoning: model.default_reasoning,
        benchmark: model.benchmark,
        plan: model.plan,
      })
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

  const buildCommonFields = () => {
    const c = caps()
    return {
      mode: c.hasKimiVariant ? draft.mode || "subscription" : undefined,
      region: c.hasKimiVariant ? draft.region || "global" : undefined,
      kimiIdentity: c.hasKimiVariant && draft.kimiIdentity.trim() ? draft.kimiIdentity.trim() : undefined,
      baseURL: c.hasBaseURLText || c.baseURLOptions ? effectiveBaseURL() : "",
      apiKey: c.hasAPIKey ? draft.apiKey.trim() || undefined : undefined,
      apiKeyCommand: c.hasAPIKey ? draft.apiKeyCommand.trim() : "",
      userAgent: c.hasUserAgent ? draft.userAgent : "",
      clientPreset: c.hasClientPreset ? draft.clientPreset : "",
      proxy: draft.proxy.trim(),
      timeoutMS: c.hasHTTPTimeout ? parsedTimeoutMS() : 0,
      acp: c.hasACP ? acpPayloadFromDraft(acp) : undefined,
      wireAPI: c.hasWireAPI ? draft.wireAPI : undefined,
      headers: c.hasWireAPI ? parseHeaders(draft.headers) : undefined,
    }
  }

  const save = async (): Promise<string | undefined> => {
    const existing = props.provider?.id
    const balanceInput = caps().hasBalance ? balancePayload(balance, true) : {}
    const common = buildCommonFields()
    if (existing) {
      await api.provider.update({
        ...balanceInput,
        ...common,
        providerID: existing,
        name: draft.name.trim() || undefined,
        displayName: draft.displayName.trim(),
        type: draft.type || undefined,
        defaultModel: draft.defaultModel.trim(),
        models: selection(),
      })
      return existing
    }
    const created = await api.provider.create({
      ...balanceInput,
      ...common,
      name: effectiveSlug(),
      displayName: draft.displayName.trim() || undefined,
      type: draft.type,
      baseURL: common.baseURL || undefined,
      apiKeyCommand: common.apiKeyCommand || undefined,
      userAgent: common.userAgent || undefined,
      clientPreset: common.clientPreset || undefined,
      proxy: common.proxy || undefined,
      timeoutMS: common.timeoutMS || undefined,
      defaultModel: draft.defaultModel.trim() || undefined,
      models: list.kept.map((entry) => ({
        id: entry.id,
        name: entry.name,
        context_window: entry.context_window,
        reasoning_levels: entry.reasoning_levels,
        default_reasoning: entry.default_reasoning,
      })),
    })
    return created?.id
  }

  const fetchModels = async () => {
    const previous = probe()
    if (!canProbeOrSave() || previous.type === "running" || previous.type === "disposed") return
    const request = new AbortController()
    setProbe(transitionProbe(previous, { type: "start", request }))
    const common = buildCommonFields()
    try {
      const timeoutMS = draft.type === "acp" ? 90_000 : 35_000
      const signal = AbortSignal.any([request.signal, AbortSignal.timeout(timeoutMS)])
      const models = await api.provider.probe(
        {
          providerID: props.provider?.id,
          name: effectiveSlug(),
          type: draft.type,
          mode: common.mode,
          region: common.region,
          kimiIdentity: common.kimiIdentity,
          baseURL: common.baseURL || props.provider?.baseURL || undefined,
          apiKey: common.apiKey,
          apiKeyCommand: common.apiKeyCommand || undefined,
          userAgent: common.userAgent || undefined,
          clientPreset: common.clientPreset || undefined,
          proxy: common.proxy || undefined,
          timeoutMS: common.timeoutMS || undefined,
          acp: common.acp,
          defaultModel: draft.defaultModel.trim() || undefined,
          wireAPI: common.wireAPI,
          headers: common.headers,
        },
        { signal },
      )
      const discovered = models ?? []
      // Refresh metadata (reasoning_levels, default_reasoning, context_window) onto
      // any already-kept models whose IDs match the probe result.
      if (discovered.length > 0 && list.kept.length > 0) {
        const byID = new Map(discovered.map((m) => [m.id, m]))
        let updated = false
        const nextKept = list.kept.map((entry) => {
          const fresh = byID.get(entry.id)
          if (!fresh) return entry
          updated = true
          return {
            ...entry,
            context_window: fresh.context_window ?? entry.context_window,
            reasoning_levels: fresh.reasoning_levels,
            default_reasoning: fresh.default_reasoning,
          }
        })
        if (updated) {
          setList("kept", nextKept)
          setList("picked", true)
        }
      }
      if (draft.type === "acp") {
        void api.provider.acp
          .inspect(
            {
              providerID: props.provider?.id,
              name: effectiveSlug(),
              type: draft.type,
              proxy: common.proxy || undefined,
              timeoutMS: common.timeoutMS || undefined,
              acp: common.acp,
            },
            { signal },
          )
          .then((info) => {
            setAcpModes(info?.modes ?? [])
            setAcpAuthMethods(info?.authMethods ?? [])
          })
          .catch(() => {})
      }
      setProbe((state) => transitionProbe(state, { type: "success", request, models: discovered }))
    } catch (error) {
      const detail = formatServerError(error, language.t)
      setProbe((state) => transitionProbe(state, { type: "failure", request, error: detail }))
    }
  }

  const submit = async () => {
    if (!canProbeOrSave()) return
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

  const kimiModeOptions = createMemo(() => [
    { value: "subscription", label: language.t("settings.providers.kimi.modeSubscription") },
    { value: "platform", label: language.t("settings.providers.kimi.modePlatform") },
  ])

  const kimiRegionOptions = createMemo(() => [
    { value: "global", label: language.t("settings.providers.kimi.regionGlobal") },
    { value: "china", label: language.t("settings.providers.kimi.regionChina") },
  ])

  const userAgentOptions = createMemo(() => [
    {
      value: "",
      label: language.t(
        draft.type === "anthropic"
          ? "settings.providers.userAgent.anthropic"
          : "settings.providers.userAgent.openai",
      ),
    },
    { value: "coddy", label: language.t("settings.providers.userAgent.coddy") },
  ])

  const clientPresetOptions = createMemo(() => [
    { value: "", label: language.t("settings.providers.clientPreset.none") },
    ...clientPresets().map((preset) => ({
      value: preset.id,
      label: preset.family ? `${preset.label} · ${preset.family}` : preset.label,
    })),
  ])

  const selectedClientPreset = createMemo(() =>
    clientPresets().find((preset) => preset.id === draft.clientPreset),
  )

  // A preset's whole point is the identity headers, its User-Agent included, so
  // it owns that header: the user_agent switch below only decides the SDK
  // banner and is therefore locked while a preset is selected. The backend
  // applies the preset after user_agent for the same reason.
  const presetUserAgent = createMemo(() =>
    selectedClientPreset()?.headers.find((header) => header.name.toLowerCase() === "user-agent")?.value,
  )

  const apiKeyPlaceholder = createMemo(() => {
    if (props.provider?.hasAPIKey) return language.t("settings.providers.custom.keyUnchanged")
    const envName = providerAPIKeyEnvVar(effectiveSlug())
    if (envName) return language.t("settings.providers.custom.apiKeyEnvPlaceholder", { env: envName })
    return language.t("settings.providers.custom.apiKeyPlaceholder")
  })

  const displayNamePlaceholder = createMemo(() => {
    const preset = PROVIDER_PRESETS.find((p) => p.id === selectedPreset())
    if (!editing() && preset) return preset.label
    return effectiveSlug()
  })

  const hasExplicitKey = createMemo(
    () =>
      Boolean(draft.apiKey.trim()) ||
      Boolean(draft.apiKeyCommand.trim()) ||
      Boolean(props.provider?.hasAPIKey && props.provider.type === draft.type),
  )

  const officialBaseOptions = createMemo(() => {
    const opts = caps().baseURLOptions
    if (!opts) return []
    return opts.map((o) => ({ value: o.value, label: language.t(o.labelKey) }))
  })

  const unresolvedOfficialBase = createMemo(() => {
    const opts = caps().baseURLOptions
    if (!opts) return false
    const stored = draft.baseURL.trim()
    return stored !== "" && matchCanonicalBaseURL(stored, opts) === ""
  })

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t(editing() ? "settings.providers.custom.edit" : "settings.providers.custom.add")}
          description={language.t("settings.providers.custom.description")}
        />
      </DialogHeader>

      <DialogBody class="min-h-0 flex-1 overflow-hidden px-3 pb-3">
        <div class="flex max-h-[calc(100dvh-160px)] min-h-0 flex-col gap-4 overflow-y-auto px-1 pt-1 sm:max-h-[72dvh]" data-scrollable>
          <Show when={!editing()}>
            <div class="flex flex-col gap-2" data-testid="provider-preset-grid">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-12-medium text-v2-text-text-muted">
                  {language.t("settings.providers.preset.choose")}
                </span>
                <Button
                  size="small"
                  variant="ghost-muted"
                  data-testid="scan-local-servers"
                  disabled={localScanning() || busy()}
                  onClick={() => void scanLocalServers()}
                >
                  <Show when={localScanning()} fallback={<Icon name="magnifying-glass" size="small" />}>
                    <Loader />
                  </Show>
                  {language.t(localScanning() ? "settings.providers.local.scanning" : "settings.providers.local.scan")}
                </Button>
              </div>
              <Show when={localScanned()}>
                <div
                  class="flex flex-col gap-1.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-2.5"
                  data-testid="local-servers-result"
                >
                  <Show
                    when={localServers().length > 0}
                    fallback={
                      <span class="text-11-regular text-v2-text-text-muted">
                        {language.t("settings.providers.local.noneFound")}
                      </span>
                    }
                  >
                    <span class="text-11-medium text-v2-text-text-muted">
                      {language.t("settings.providers.local.found", { count: localServers().length })}
                    </span>
                    <div class="flex flex-wrap gap-1.5">
                      <For each={localServers()}>
                        {(srv) => (
                          <button
                            type="button"
                            class="inline-flex max-w-full flex-wrap items-center gap-1.5 rounded-md border-[0.5px] border-v2-border-border-strong bg-v2-background-bg-base px-2.5 py-1 text-left text-12-medium text-v2-text-text-strong transition-colors hover:bg-v2-overlay-simple-overlay-hover"
                            onClick={() => applyLocalServer(srv)}
                          >
                            <span>{srv.name}</span>
                            <span class="min-w-0 truncate text-11-regular text-v2-text-text-muted">{srv.baseURL}</span>
                            <span class="rounded bg-v2-overlay-simple-overlay-hover px-1.5 py-0.5 text-10-medium text-v2-text-text-muted">
                              {language.t("settings.providers.local.modelsCount", { count: srv.models.length })}
                            </span>
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              </Show>
              <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
                <For each={PROVIDER_PRESETS}>
                  {(preset) => {
                    const active = () => selectedPreset() === preset.id
                    return (
                      <button
                        type="button"
                        data-testid={`provider-preset-${preset.id}`}
                        aria-pressed={active()}
                        class="flex flex-col items-start gap-0.5 rounded-lg border-[0.5px] px-3 py-2 text-left transition-colors"
                        classList={{
                          "border-v2-border-border-strong bg-v2-overlay-simple-overlay-hover": active(),
                          "border-v2-border-border-muted bg-v2-background-bg-layer-01 hover:bg-v2-overlay-simple-overlay-hover":
                            !active(),
                        }}
                        onClick={() => applyPreset(preset)}
                      >
                        <span class="text-13-medium text-v2-text-text-strong">{preset.label}</span>
                        <span class="line-clamp-2 text-11-regular text-v2-text-text-muted">
                          {language.t(preset.descriptionKey)}
                        </span>
                      </button>
                    )
                  }}
                </For>
              </div>
            </div>
          </Show>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.displayNameHint")}>
                {language.t("settings.providers.custom.displayName")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                placeholder={displayNamePlaceholder()}
                autocomplete="off"
                value={draft.displayName}
                onInput={(event) => setDraft("displayName", event.currentTarget.value)}
              />
            </Field>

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
                onSelect={(value) => value && applyTypeDefaults(value)}
              />
            </Field>
          </div>

          <Show when={caps().hasBaseURLText}>
            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.custom.baseURLHint")}>
                {language.t("settings.providers.custom.baseURL")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                placeholder={defaultBaseURLPlaceholder(draft.type, editing() ? undefined : selectedPreset())}
                autocomplete="off"
                spellcheck={false}
                value={draft.baseURL}
                onInput={(event) => setDraft("baseURL", event.currentTarget.value)}
              />
            </Field>
          </Show>

          <Show when={caps().baseURLOptions}>
            <Field class="min-w-0">
              <Field.Label
                tooltip={language.t(
                  draft.type === "neuraldeep"
                    ? "settings.providers.neuraldeep.baseHint"
                    : "settings.providers.opencode.baseHint",
                )}
              >
                {language.t("settings.providers.custom.baseURL")}
              </Field.Label>
              <Select
                class="!w-full min-w-0"
                appearance="base"
                options={officialBaseOptions()}
                current={
                  officialBaseOptions().find((o) => o.value === effectiveBaseURL()) ?? officialBaseOptions()[0]
                }
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setDraft("baseURL", o.value)}
              />
            </Field>
          </Show>

          <Show when={unresolvedOfficialBase()}>
            <p class="m-0 text-12-regular text-v2-state-fg-warning">
              {language.t("settings.providers.officialBaseFallback", {
                value: draft.baseURL.trim(),
                fallback: effectiveBaseURL(),
              })}
            </p>
          </Show>

          <Show when={caps().hasKimiVariant}>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2" data-testid="kimi-variant-fields">
              <Field class="min-w-0">
                <Field.Label tooltip={language.t("settings.providers.kimi.modeHint")}>
                  {language.t("settings.providers.kimi.mode")}
                </Field.Label>
                <Select
                  class="!w-full min-w-0"
                  appearance="base"
                  options={kimiModeOptions()}
                  current={kimiModeOptions().find((o) => o.value === (draft.mode || "subscription")) ?? kimiModeOptions()[0]}
                  value={(o) => o.value}
                  label={(o) => o.label}
                  onSelect={(o) => o && setDraft("mode", o.value)}
                />
              </Field>

              <Field class="min-w-0">
                <Field.Label tooltip={language.t("settings.providers.kimi.regionHint")}>
                  {language.t("settings.providers.kimi.region")}
                </Field.Label>
                <Select
                  class="!w-full min-w-0"
                  appearance="base"
                  options={kimiRegionOptions()}
                  current={kimiRegionOptions().find((o) => o.value === (draft.region || "global")) ?? kimiRegionOptions()[0]}
                  value={(o) => o.value}
                  label={(o) => o.label}
                  onSelect={(o) => o && setDraft("region", o.value)}
                />
              </Field>
            </div>
          </Show>

          <Show when={caps().authProviderType}>
            {(authType) => (
              <ProviderAuthField
                providerType={authType()}
                providerName={effectiveSlug()}
                apiBase={draft.type === "neuraldeep" ? effectiveBaseURL() : undefined}
                proxy={draft.proxy.trim() || undefined}
                mode={draft.type === "kimi" ? draft.mode || "subscription" : undefined}
                region={draft.type === "kimi" ? draft.region || "global" : undefined}
                kimiIdentity={draft.type === "kimi" ? draft.kimiIdentity : undefined}
                hasExplicitKey={caps().supportsKeyShadowing ? hasExplicitKey() : false}
                onKimiIdentity={(identity) => updateDraft("kimiIdentity", identity)}
              />
            )}
          </Show>

          <Show when={caps().hasACP}>
            <AcpFields
              draft={acp}
              set={setAcp}
              discoveredModes={acpModes()}
              discoveredAuthMethods={acpAuthMethods()}
              onMutate={() => stopProbe({ type: "reset" })}
            />
          </Show>

          <Show when={caps().hasAPIKey}>
            <Field>
              <Field.Label
                tooltip={language.t(
                  caps().supportsKeyShadowing
                    ? "settings.providers.custom.apiKeyOptionalOverrideHint"
                    : "settings.providers.custom.apiKeyHint",
                )}
              >
                {language.t(
                  draft.type === "devin"
                    ? "settings.providers.devin.sessionToken"
                    : "settings.providers.custom.apiKey",
                )}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0"
                type="password"
                invalid={needsReplacementKey()}
                placeholder={apiKeyPlaceholder()}
                autocomplete="off"
                value={draft.apiKey}
                onInput={(event) => setDraft("apiKey", event.currentTarget.value)}
              />
            </Field>
          </Show>

          <Show when={needsReplacementKey()}>
            <p
              role="alert"
              class="m-0 rounded-md border-[0.5px] border-v2-state-border-warning bg-v2-background-bg-layer-01 px-3 py-2 text-12-regular text-v2-state-fg-warning"
            >
              {language.t("settings.providers.custom.replaceKey")}
            </p>
          </Show>

          <Show when={caps().hasBalance}>
            <BalanceFields
              draft={balance}
              set={setBalance}
              hasToken={props.provider?.hasBalanceToken}
              providerType={draft.type}
            />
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
                  <Field.Label tooltip={language.t("settings.providers.custom.slugHint")}>
                    {language.t("settings.providers.custom.slug")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0 font-mono text-12-regular"
                    placeholder={nextAvailableSlug(draft.type, props.existingSlugs ?? initialSlugs)}
                    autocomplete="off"
                    spellcheck={false}
                    value={draft.name}
                    onInput={(event) => {
                      const val = event.currentTarget.value
                      setSlugCustomized(val.trim().length > 0)
                      setDraft("name", val)
                    }}
                  />
                </Field>

                <Field>
                  <Field.Label tooltip={language.t("settings.providers.custom.defaultModelHint")}>
                    {language.t("settings.providers.custom.defaultModel")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    autocomplete="off"
                    spellcheck={false}
                    value={draft.defaultModel}
                    onInput={(event) => setDraft("defaultModel", event.currentTarget.value)}
                  />
                </Field>

                <Show when={caps().hasAPIKey}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.apiKeyCommand.hint")}>
                      {language.t("settings.providers.apiKeyCommand.label")}
                    </Field.Label>
                    <TextInput
                      class="!w-full min-w-0 font-mono text-12-regular"
                      autocomplete="off"
                      spellcheck={false}
                      placeholder={language.t("settings.providers.apiKeyCommand.placeholder")}
                      value={draft.apiKeyCommand}
                      onInput={(event) => setDraft("apiKeyCommand", event.currentTarget.value)}
                    />
                  </Field>
                </Show>

                <Show when={caps().hasUserAgent}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.userAgent.hint")}>
                      {language.t("settings.providers.userAgent.label")}
                    </Field.Label>
                    <Select
                      class="!w-full min-w-0"
                      appearance="base"
                      disabled={Boolean(draft.clientPreset)}
                      options={userAgentOptions()}
                      current={userAgentOptions().find((o) => o.value === (draft.userAgent === "coddy" ? "coddy" : "")) ?? userAgentOptions()[0]}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && setDraft("userAgent", o.value)}
                    />
                    <Show when={draft.clientPreset}>
                      <p class="m-0 text-11-regular text-v2-text-text-muted">
                        {presetUserAgent()
                          ? language.t("settings.providers.clientPreset.ownsUserAgent", { value: presetUserAgent()! })
                          : language.t("settings.providers.clientPreset.ownsUserAgentGeneric")}
                      </p>
                    </Show>
                  </Field>
                </Show>

                <Show when={caps().hasClientPreset}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.clientPreset.hint")}>
                      {language.t("settings.providers.clientPreset.label")}
                    </Field.Label>
                    <Select
                      class="!w-full min-w-0"
                      appearance="base"
                      options={clientPresetOptions()}
                      current={
                        clientPresetOptions().find((o) => o.value === draft.clientPreset) ??
                        clientPresetOptions()[0]
                      }
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && setDraft("clientPreset", o.value)}
                    />
                    <p class="m-0 text-11-regular text-v2-text-text-muted">
                      {language.t("settings.providers.clientPreset.disclaimer")}
                    </p>
                    <Show when={selectedClientPreset()}>
                      {(preset) => (
                        <p class="m-0 text-11-regular text-v2-text-text-muted">
                          {preset().note} · {language.t("settings.providers.clientPreset.source")} {preset().source}
                        </p>
                      )}
                    </Show>
                  </Field>
                </Show>

                <Show when={caps().hasWireAPI}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.custom.wireAPIHint")}>
                      {language.t("settings.providers.custom.wireAPI")}
                    </Field.Label>
                    <Select
                      class="!w-full min-w-0"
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

                <ProxyFields value={draft.proxy} onChange={(next) => setDraft("proxy", next)} />

                <Show when={caps().hasHTTPTimeout}>
                  <Field>
                    <Field.Label tooltip={language.t("settings.providers.timeoutMS.hint")}>
                      {language.t("settings.providers.timeoutMS.label")}
                    </Field.Label>
                    <TextInput
                      class="!w-full min-w-0"
                      type="number"
                      numeric
                      min="0"
                      placeholder="0"
                      value={draft.timeoutMS}
                      onInput={(event) => setDraft("timeoutMS", event.currentTarget.value)}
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
                disabled={!canProbeOrSave()}
                onClick={() => void fetchModels()}
              >
                {language.t("settings.providers.custom.fetchModels")}
              </Button>
            </div>

            <Show when={candidates().length > 0}>
              <div class="flex flex-wrap items-center gap-2">
                <TextInput
                  appearance="small"
                  class="w-full min-w-0 flex-1 sm:w-auto sm:min-w-[160px]"
                  placeholder={language.t("settings.providers.custom.filterModels")}
                  value={modelQuery()}
                  onInput={(e) => setModelQuery(e.currentTarget.value)}
                />
                <Button
                  size="small"
                  variant={modelSortByIntel() ? "contrast" : "ghost-muted"}
                  onClick={() => setModelSortByIntel((prev) => !prev)}
                >
                  <Icon name="sort" size="small" />
                  {language.t(modelSortByIntel() ? "settings.models.sort.intelligence" : "settings.models.sort.name")}
                </Button>
                <Show when={candidatesHasPlan()}>
                  <Button
                    size="small"
                    variant={modelPlanEligibleOnly() ? "contrast" : "ghost-muted"}
                    onClick={() => setModelPlanEligibleOnly((prev) => !prev)}
                  >
                    <Icon name="check-small" size="small" />
                    {language.t("settings.models.filter.planEligibleOnly")}
                  </Button>
                </Show>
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
                      {(() => {
                        const state = probe()
                        if (state.type === "failed") {
                          return state.error || language.t("settings.providers.custom.probeFailed")
                        }
                        if (state.type === "ready") return language.t("settings.providers.custom.noModels")
                        return language.t("settings.providers.custom.modelsIdle")
                      })()}
                    </span>
                  }
                >
                  <For each={filteredCandidates()}>
                    {(model) => (
                      <div
                        class="flex items-center gap-2 px-2.5 py-1 hover:bg-v2-overlay-simple-overlay-hover"
                        classList={{ "opacity-60": model.plan?.eligible === false }}
                      >
                        <span
                          class="min-w-0 flex-1 truncate text-13-regular"
                          title={model.benchmark?.summary || model.id}
                        >
                          {model.name || model.id}
                        </span>
                        <Show when={model.benchmark?.intelligence}>
                          {(score) => (
                            <span
                              class="shrink-0 rounded bg-v2-overlay-simple-overlay-hover px-1.5 py-0.5 font-mono text-11-medium tabular-nums"
                              classList={{
                                "text-v2-text-text-base": score() >= 45,
                                "text-v2-text-text-muted": score() < 45,
                              }}
                              title={language.t("model.benchmark.tooltip", { score: score().toFixed(1) })}
                            >
                              {language.t("model.benchmark.intelligence", { score: score().toFixed(1) })}
                            </span>
                          )}
                        </Show>
                        <Show when={model.plan}>
                          {(plan) => (
                            <span
                              class="shrink-0 rounded px-1.5 py-0.5 font-mono text-11-regular"
                              classList={{
                                "bg-v2-overlay-simple-overlay-hover text-v2-state-fg-success": plan().eligible && plan().free,
                                "bg-v2-overlay-simple-overlay-hover text-v2-text-text-muted": plan().eligible && !plan().free,
                                "bg-v2-state-bg-danger-subtle text-v2-state-fg-danger": !plan().eligible,
                              }}
                            >
                              {plan().free
                                ? language.t("model.plan.free")
                                : plan().eligible
                                  ? plan().monthlyCredits
                                    ? language.t("model.plan.credits", {
                                        plan: plan().plan,
                                        credits: plan().monthlyCredits!,
                                      })
                                    : plan().plan
                                  : language.t("model.plan.ineligible")}
                            </span>
                          )}
                        </Show>
                        <Show when={(model.reasoning_levels?.length ?? 0) > 0}>
                          <span
                            class="shrink-0 rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-1.5 py-0.5 font-mono text-11-regular text-v2-text-text-muted"
                            title={language.t("settings.providers.acp.thinkingLevels")}
                          >
                            {model.reasoning_levels!.join("/")}
                          </span>
                        </Show>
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
                              : keep({
                                  id: model.id,
                                  name: model.name || model.id,
                                  context_window: model.context_window,
                                  reasoning_levels: model.reasoning_levels,
                                  default_reasoning: model.default_reasoning,
                                  benchmark: model.benchmark,
                                  plan: model.plan,
                                })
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
                      <span
                        class="inline-flex max-w-full items-center gap-1 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 py-0.5 text-12-regular"
                        classList={{ "opacity-60": entry.plan?.eligible === false }}
                      >
                        <span class="min-w-0 truncate" title={entry.benchmark?.summary || entry.name}>
                          {entry.name}
                        </span>
                        <Show when={entry.benchmark?.intelligence}>
                          {(score) => (
                            <span class="shrink-0 font-mono text-[10px] text-v2-text-text-muted tabular-nums">
                              {score().toFixed(1)}
                            </span>
                          )}
                        </Show>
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

            <div class="flex flex-wrap items-center gap-2 sm:flex-nowrap">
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
              <Button variant="outline" class="shrink-0" disabled={!list.manual.trim()} onClick={addManual}>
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
          disabled={!canProbeOrSave()}
          onClick={() => void submit()}
        >
          {editing() ? language.t("common.save") : language.t("settings.providers.custom.add")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

export default AddProviderDialog
