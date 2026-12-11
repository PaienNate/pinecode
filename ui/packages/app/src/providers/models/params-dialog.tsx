import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import type { ModelDoctorReport } from "@opencode/client/heyapi"
import { type Component, For, Show, createMemo, createSignal, onMount, untrack } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import "@/shell/commands/dialog.css"

type ParamsView = { status: "loading" } | { status: "ready" } | { status: "saving" } | { status: "failed"; message: string }

export type FallbackModelOption = {
  id: string
  name: string
  providerName: string
}

type Draft = {
  maxContextTokens: string
  maxTokens: string
  temperature: string
  multimodal: boolean
  stream: boolean
  reasoningLevels: string
  reasoningDefault: string
  allowReasoningOff: boolean
  toolset: string
  fallbackModels: string[]
}

const emptyDraft = (): Draft => ({
  maxContextTokens: "",
  maxTokens: "",
  temperature: "",
  multimodal: false,
  stream: true,
  reasoningLevels: "",
  reasoningDefault: "",
  allowReasoningOff: false,
  toolset: "",
  fallbackModels: [],
})

const textOf = (value: number | undefined) => (value && value > 0 ? String(value) : "")

const doctorCheckLabel = (name: string, t: ReturnType<typeof useLanguage>["t"]) => {
  switch (name) {
    case "streaming":
      return t("settings.models.doctor.check.streaming")
    case "system_prompt":
      return t("settings.models.doctor.check.system_prompt")
    case "tool_call":
      return t("settings.models.doctor.check.tool_call")
    case "parallel_tool_calls":
      return t("settings.models.doctor.check.parallel_tool_calls")
    default:
      return name
  }
}

export const DialogModelParams: Component<{
  model: string
  name: string
  provider: string
  availableModels?: FallbackModelOption[]
  initialDoctor?: ModelDoctorReport
  onDoctorUpdate?: (report: ModelDoctorReport) => void
}> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const serverSdk = useServerSDK()

  const [view, setView] = createSignal<ParamsView>({ status: "loading" })
  const [draft, setDraft] = createStore<Draft>(emptyDraft())
  const [reported, setReported] = createSignal(0)
  const [reportedOutput, setReportedOutput] = createSignal(0)
  const [temperatureSupported, setTemperatureSupported] = createSignal(true)
  const [loadedModels, setLoadedModels] = createSignal<FallbackModelOption[]>(untrack(() => props.availableModels ?? []))
  const [doctorReport, setDoctorReport] = createSignal<ModelDoctorReport | undefined>(untrack(() => props.initialDoctor))
  const [doctorRunning, setDoctorRunning] = createSignal(false)

  const failure = () => {
    const current = view()
    return current.status === "failed" ? current.message : undefined
  }
  const busy = () => view().status === "saving"

  const modelOptionMap = createMemo(() => {
    const map = new Map<string, FallbackModelOption>()
    for (const opt of loadedModels()) {
      map.set(opt.id, opt)
    }
    return map
  })

  const fallbackCandidates = createMemo(() => {
    const chosen = new Set([props.model, ...draft.fallbackModels])
    return loadedModels().filter((item) => !chosen.has(item.id))
  })

  const fallbackLabel = (ref: string) => {
    const found = modelOptionMap().get(ref)
    if (found) return `${found.name} · ${found.providerName}`
    return ref
  }

  const addFallback = (opt: FallbackModelOption | null | undefined) => {
    if (!opt || opt.id === props.model || draft.fallbackModels.includes(opt.id)) return
    setDraft("fallbackModels", (prev) => [...prev, opt.id])
  }

  const removeFallback = (ref: string) => {
    setDraft("fallbackModels", (prev) => prev.filter((item) => item !== ref))
  }

  const moveFallbackUp = (index: number) => {
    if (index <= 0) return
    setDraft("fallbackModels", (prev) => {
      const next = [...prev]
      const [item] = next.splice(index, 1)
      next.splice(index - 1, 0, item)
      return next
    })
  }

  const runDoctor = async () => {
    if (doctorRunning()) return
    setDoctorRunning(true)
    try {
      const report = await serverSdk.api.model.doctor.run({ model: props.model })
      if (report) {
        setDoctorReport(report)
        props.onDoctorUpdate?.(report)
        const total = report.checks.filter((c) => !c.skipped).length || report.checks.length
        const passed = report.checks.filter((c) => c.ok).length
        showToast({
          variant: report.allOK ? "success" : "default",
          title: language.t(report.allOK ? "settings.models.doctor.passed" : "settings.models.doctor.partial", {
            passed,
            total,
          }),
        })
      }
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setDoctorRunning(false)
    }
  }

  onMount(() => {
    const configReq = serverSdk.api.model.config.list()
    const doctorReq = props.initialDoctor
      ? Promise.resolve(undefined)
      : serverSdk.api.model.doctor.list().catch(() => undefined)
    const needAvailable = !(props.availableModels && props.availableModels.length > 0)
    const modelListReq = serverSdk.api.model.list().catch(() => undefined)
    const providerListReq = needAvailable ? serverSdk.api.provider.list().catch(() => undefined) : Promise.resolve(undefined)

    void Promise.all([configReq, doctorReq, modelListReq, providerListReq])
      .then(([body, docList, modRes, prvRes]) => {
        if (docList?.data) {
          const hit = docList.data.find((rep) => rep.model === props.model)
          if (hit) setDoctorReport(hit)
        }
        const currentInfo = (modRes?.data ?? []).find((m) => m.id === props.model)
        if (currentInfo) {
          if (currentInfo.limit.output > 0) setReportedOutput(currentInfo.limit.output)
          if (currentInfo.capabilities.temperature === false) setTemperatureSupported(false)
        }
        if (needAvailable && modRes) {
          const providerNames = new Map<string, string>()
          for (const p of prvRes?.data ?? []) {
            providerNames.set(p.id, p.name || p.id)
          }
          const options: FallbackModelOption[] = (modRes.data ?? []).map((m) => ({
            id: m.id,
            name: m.name || m.modelID,
            providerName: providerNames.get(m.providerID) ?? m.providerID,
          }))
          setLoadedModels(options)
        }

        const entry = (body?.data ?? []).find((item) => item.params.model === props.model)
        if (!entry) {
          setView({ status: "ready" })
          return
        }

        const params = entry.params
        setReported(entry.reported_context_window)
        setDraft({
          maxContextTokens: textOf(params.max_context_tokens),
          maxTokens: textOf(params.max_tokens),
          temperature: textOf(params.temperature),
          multimodal: params.multimodal === true,
          stream: params.stream !== false,
          reasoningLevels: (params.reasoning_levels ?? []).join(", "),
          reasoningDefault: params.reasoning_default ?? "",
          allowReasoningOff: params.allow_reasoning_off === true,
          toolset: params.toolset ?? "",
          fallbackModels: [...(params.fallback_models ?? [])],
        })
        setView({ status: "ready" })
      })
      .catch((error) => setView({ status: "failed", message: formatServerError(error, language.t) }))
  })

  const number = (raw: string) => {
    const parsed = Number(raw.trim())
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 0
  }

  const save = () => {
    if (busy()) return
    setView({ status: "saving" })

    const levels = draft.reasoningLevels
      .split(",")
      .map((level) => level.trim())
      .filter((level) => level !== "")

    void serverSdk.api.model.config
      .update({
        model: props.model,
        max_context_tokens: number(draft.maxContextTokens),
        max_tokens: number(draft.maxTokens),
        temperature: number(draft.temperature),
        multimodal: draft.multimodal,
        stream: draft.stream,
        reasoning_levels: levels,
        reasoning_default: draft.reasoningDefault.trim(),
        allow_reasoning_off: draft.allowReasoningOff,
        toolset: draft.toolset.trim(),
        fallback_models: [...draft.fallbackModels],
      })
      .then(
        () => {
          showToast({ variant: "success", title: language.t("auth.saved") })
          dialog.close()
        },
        (error) => {
          const msg = formatServerError(error, language.t)
          setView({ status: "failed", message: msg })
          showToast({ variant: "error", title: language.t("common.requestFailed"), description: msg })
        },
      )
  }

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup title={props.name} description={props.provider} />
      </DialogHeader>
      <DialogBody>
        <div class="flex max-h-[calc(100dvh-160px)] min-h-0 flex-1 flex-col overflow-y-auto sm:max-h-[68dvh]" data-scrollable>
          <Show
            when={view().status !== "loading"}
            fallback={
              <div class="flex items-center justify-center gap-2 py-10 text-13-regular text-v2-text-text-muted">
                <Loader />
                <span>{language.t("common.loading")}</span>
              </div>
            }
          >
            <div class="flex flex-col gap-4 px-4 pb-4">
              <Show when={failure()}>
                {(message) => (
                  <p
                    role="alert"
                    class="m-0 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
                  >
                    {message()}
                  </p>
                )}
              </Show>

              <div class="flex flex-col gap-1.5">
                <Field>
                  <Field.Label tooltip={language.t("settings.models.params.context.description")}>
                    {language.t("settings.models.params.context.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    numeric
                    inputMode="numeric"
                    disabled={busy()}
                    value={draft.maxContextTokens}
                    placeholder={reported() > 0 ? String(reported()) : language.t("settings.models.params.context.default")}
                    onInput={(e) => setDraft("maxContextTokens", e.currentTarget.value)}
                  />
                </Field>
                <Show when={reported() > 0}>
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.models.params.context.reported", {
                        tokens: reported().toLocaleString(language.intl()),
                      })}
                    </span>
                    <Button
                      size="small"
                      variant="ghost-muted"
                      onClick={() => setDraft("maxContextTokens", String(reported()))}
                    >
                      {language.t("settings.models.params.context.use", { tokens: reported().toLocaleString(language.intl()) })}
                    </Button>
                  </div>
                </Show>
                <Show when={reported() === 0}>
                  <span class="text-11-regular text-v2-text-text-muted">
                    {language.t("settings.models.params.context.unreported")}
                  </span>
                </Show>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.maxTokens.description")}>
                    {language.t("settings.models.params.maxTokens.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    numeric
                    inputMode="numeric"
                    disabled={busy()}
                    placeholder={reportedOutput() > 0 ? String(reportedOutput()) : undefined}
                    value={draft.maxTokens}
                    onInput={(e) => setDraft("maxTokens", e.currentTarget.value)}
                  />
                </Field>

                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.temperature.description")}>
                    {language.t("settings.models.params.temperature.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    numeric
                    inputMode="decimal"
                    disabled={busy() || !temperatureSupported()}
                    value={draft.temperature}
                    onInput={(e) => setDraft("temperature", e.currentTarget.value)}
                  />
                  <Show when={!temperatureSupported()}>
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.models.params.temperature.unsupported")}
                    </span>
                  </Show>
                </Field>
              </div>

              <div class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3">
                <Switch
                  checked={draft.multimodal}
                  disabled={busy()}
                  description={language.t("settings.models.params.multimodal.description")}
                  onChange={(checked) => setDraft("multimodal", checked)}
                >
                  {language.t("settings.models.params.multimodal.label")}
                </Switch>

                <Switch
                  checked={draft.stream}
                  disabled={busy()}
                  description={language.t("settings.models.params.stream.description")}
                  onChange={(checked) => setDraft("stream", checked)}
                >
                  {language.t("settings.models.params.stream.label")}
                </Switch>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.reasoningLevels.description")}>
                    {language.t("settings.models.params.reasoningLevels.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    disabled={busy()}
                    value={draft.reasoningLevels}
                    placeholder="low, medium, high"
                    onInput={(e) => setDraft("reasoningLevels", e.currentTarget.value)}
                  />
                </Field>

                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.reasoningDefault.description")}>
                    {language.t("settings.models.params.reasoningDefault.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    disabled={busy()}
                    value={draft.reasoningDefault}
                    onInput={(e) => setDraft("reasoningDefault", e.currentTarget.value)}
                  />
                </Field>
              </div>

              <Switch
                checked={draft.allowReasoningOff}
                disabled={busy()}
                description={language.t("settings.models.params.reasoningOff.description")}
                onChange={(checked) => setDraft("allowReasoningOff", checked)}
              >
                {language.t("settings.models.params.reasoningOff.label")}
              </Switch>

              <Field>
                <Field.Label tooltip={language.t("settings.models.params.toolset.description")}>
                  {language.t("settings.models.params.toolset.label")}
                </Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  disabled={busy()}
                  value={draft.toolset}
                  onInput={(e) => setDraft("toolset", e.currentTarget.value)}
                />
              </Field>

              <div
                class="flex flex-col gap-2 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3"
                data-testid="model-fallback-section"
              >
                <Field>
                  <Field.Label tooltip={language.t("settings.models.params.fallback.description")}>
                    {language.t("settings.models.params.fallback.label")}
                  </Field.Label>
                  <Show
                    when={draft.fallbackModels.length > 0}
                    fallback={
                      <span class="text-11-regular text-v2-text-text-muted">
                        {language.t("settings.models.params.fallback.empty")}
                      </span>
                    }
                  >
                    <div class="flex flex-col gap-1.5">
                      <For each={draft.fallbackModels}>
                        {(ref, index) => (
                          <div class="flex items-center justify-between gap-2 rounded-md border-[0.5px] border-v2-border-border-base bg-v2-background-bg-base px-2.5 py-1.5">
                            <span class="min-w-0 truncate text-12-regular text-v2-text-text-strong">
                              <span class="mr-1.5 text-v2-text-text-muted">{index() + 1}.</span>
                              {fallbackLabel(ref)}
                            </span>
                            <div class="flex shrink-0 items-center gap-0.5">
                              <Show when={index() > 0}>
                                <IconButton
                                  size="small"
                                  variant="ghost-muted"
                                  icon="arrow-up"
                                  aria-label="Move up"
                                  disabled={busy()}
                                  onClick={() => moveFallbackUp(index())}
                                />
                              </Show>
                              <IconButton
                                size="small"
                                variant="ghost-muted"
                                icon="close"
                                aria-label={language.t("settings.models.params.fallback.remove")}
                                disabled={busy()}
                                onClick={() => removeFallback(ref)}
                              />
                            </div>
                          </div>
                        )}
                      </For>
                    </div>
                  </Show>
                  <Show when={fallbackCandidates().length > 0}>
                    <div class="pt-1">
                      <Select
                        class="!w-full min-w-0"
                        appearance="base"
                        disabled={busy()}
                        options={fallbackCandidates()}
                        current={undefined}
                        placeholder={language.t("settings.models.params.fallback.addPlaceholder")}
                        value={(opt) => opt.id}
                        label={(opt) => `${opt.name} · ${opt.providerName}`}
                        onSelect={(opt) => addFallback(opt)}
                      />
                    </div>
                  </Show>
                </Field>
              </div>

              <div
                class="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3"
                data-testid="model-doctor-section"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span class="text-13-medium text-v2-text-text-strong">
                      {language.t("settings.models.doctor.title")}
                    </span>
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.models.doctor.description")}
                    </span>
                  </div>
                  <Button
                    size="small"
                    variant="ghost-muted"
                    class="shrink-0"
                    data-testid="run-model-doctor"
                    disabled={doctorRunning() || busy()}
                    onClick={() => void runDoctor()}
                  >
                    <Show when={doctorRunning()} fallback={<Icon name="check-small" size="small" />}>
                      <Loader />
                    </Show>
                    {language.t(doctorRunning() ? "settings.models.doctor.running" : "settings.models.doctor.run")}
                  </Button>
                </div>

                <Show
                  when={doctorReport()}
                  fallback={
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.models.doctor.notTested")}
                    </span>
                  }
                >
                  {(report) => (
                    <div class="flex flex-col gap-1.5">
                      <For each={report().checks}>
                        {(check) => (
                          <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-md border-[0.5px] border-v2-border-border-base bg-v2-background-bg-base px-2.5 py-1.5 text-12-regular">
                            <div class="flex min-w-0 flex-1 items-center gap-2">
                              <span
                                class="shrink-0 font-mono text-12-medium"
                                classList={{
                                  "text-v2-state-fg-success": check.ok,
                                  "text-v2-text-text-muted": !check.ok && check.skipped,
                                  "text-v2-state-fg-danger": !check.ok && !check.skipped,
                                }}
                              >
                                {check.ok ? "✓" : check.skipped ? "–" : "✗"}
                              </span>
                              <span class="shrink-0 text-v2-text-text-strong">
                                {doctorCheckLabel(check.name, language.t)}
                              </span>
                              <span class="min-w-0 truncate text-11-regular text-v2-text-text-muted" title={check.detail}>
                                {check.skipped ? language.t("settings.models.doctor.skipped") : check.detail}
                              </span>
                            </div>
                            <Show when={check.latencyMS > 0}>
                              <span class="shrink-0 font-mono text-11-regular text-v2-text-text-muted">
                                {(check.firstTokenMS ?? 0) > 0 ? `TTFT ${check.firstTokenMS}ms` : `${check.latencyMS}ms`}
                              </span>
                            </Show>
                          </div>
                        )}
                      </For>
                    </div>
                  )}
                </Show>
              </div>
            </div>
          </Show>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost-muted" onClick={() => dialog.close()} disabled={busy()}>
          {language.t("common.cancel")}
        </Button>
        <Button variant="submit" onClick={save} disabled={busy() || view().status === "loading"} aria-busy={busy()}>
          {language.t(busy() ? "common.saving" : "common.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
