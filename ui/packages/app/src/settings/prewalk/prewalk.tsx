import { Button } from "@opencode/ui/button"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { Show, createMemo, createSignal, onCleanup, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { SettingsRow } from "@/settings/row"
import { showToast } from "@/shell/notifications/toast"

type ModelOption = {
  value: string
  label: string
  meta?: string
}

// The prewalk page. It shows the economics rather than hiding them: the whole
// feature is a bet that the remaining work is cheap enough for a cheaper model,
// and a reader cannot make that bet without seeing what each target costs and
// how much it can hold.
export function SettingsPrewalk(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const api = useServerSDK().api.prewalk
  type Settings = Awaited<ReturnType<typeof api.settings.get>>

  const [settings, setSettings] = createSignal<Settings>()
  const [savedSnapshot, setSavedSnapshot] = createSignal("")
  const [judgeKey, setJudgeKey] = createSignal("")
  const [clearJudgeKey, setClearJudgeKey] = createSignal(false)
  const [loading, setLoading] = createSignal(true)
  const [busy, setBusy] = createSignal(false)
  const [loadError, setLoadError] = createSignal<string>()
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const options = () => ({ signal: controller.signal })

  const serialize = (s: Settings) =>
    JSON.stringify({
      enabled: s.enabled,
      from: s.from,
      into: s.into,
      auto: s.auto,
      autoTarget: s.autoTarget,
      threshold: s.threshold,
      escalateTimeoutMs: s.escalateTimeoutMs,
      judgeURL: s.judgeURL,
      judgeModel: s.judgeModel,
      judgeTimeout: s.judgeTimeout,
    })

  const dirty = createMemo(() => {
    const current = settings()
    if (!current) return false
    return serialize(current) !== savedSnapshot() || judgeKey().length > 0 || clearJudgeKey()
  })

  const load = async () => {
    setLoading(true)
    setLoadError(undefined)
    try {
      const next = await api.settings.get(undefined, options())
      setSettings(next)
      setSavedSnapshot(serialize(next))
      setJudgeKey("")
      setClearJudgeKey(false)
    } catch (error) {
      if (!controller.signal.aborted) setLoadError(formatServerError(error, language.t))
    } finally {
      if (!controller.signal.aborted) setLoading(false)
    }
  }
  onMount(() => void load())

  const change = (patch: Partial<Settings>) => setSettings((current) => current && { ...current, ...patch })

  const save = async () => {
    const current = settings()
    if (!current || busy()) return
    setBusy(true)
    try {
      const updated = await api.settings.update(
        {
          enabled: current.enabled,
          from: current.from,
          into: current.into,
          auto: current.auto,
          autoTarget: current.autoTarget,
          threshold: current.threshold,
          escalateTimeoutMs: current.escalateTimeoutMs,
          judgeURL: current.judgeURL,
          judgeModel: current.judgeModel,
          judgeTimeout: current.judgeTimeout,
          ...(clearJudgeKey() ? { judgeKey: "" } : judgeKey() ? { judgeKey: judgeKey() } : {}),
        },
        options(),
      )
      setSettings(updated)
      setSavedSnapshot(serialize(updated))
      setJudgeKey("")
      setClearJudgeKey(false)
      showToast({ variant: "success", title: language.t("settings.prewalk.saved") })
    } catch (error) {
      if (!controller.signal.aborted) {
        showToast({ variant: "error", title: formatServerError(error, language.t) })
      }
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }

  const formatTargetLabel = (modelRef: string, modelName?: string, providerName?: string) => {
    const m = modelName?.trim()
    const p = providerName?.trim()
    if (m && p) return `${m} · ${p}`
    if (m) return m
    return modelRef
  }

  const targetOptions = createMemo<ModelOption[]>(() => {
    const list = settings()?.targets ?? []
    return list.map((target) => {
      const parts: string[] = []
      if (target.price) parts.push(target.price)
      if (target.netTokens) parts.push(`${Math.round(target.netTokens / 1000)}k`)
      return {
        value: target.model,
        label: formatTargetLabel(target.model, target.modelName, target.providerName),
        meta: parts.join(" · ") || undefined,
      }
    })
  })

  const fallbackLabel = (currentValue: string): string => {
    const targets = settings()?.targets ?? []
    const slash = currentValue.indexOf("/")
    if (slash <= 0) return currentValue
    const providerKey = currentValue.slice(0, slash)
    const rest = currentValue.slice(slash + 1)
    const colon = rest.lastIndexOf(":")
    const bareModel = colon > 0 ? rest.slice(0, colon) : rest
    const variant = colon > 0 ? rest.slice(colon + 1) : ""
    const exact = targets.find((t) => t.model === `${providerKey}/${bareModel}`)
    if (exact) {
      const base = formatTargetLabel(exact.model, exact.modelName, exact.providerName)
      return variant ? `${base} (${variant})` : base
    }
    const sameProvider = targets.find((t) => t.model.startsWith(`${providerKey}/`) && t.providerName)
    if (sameProvider?.providerName) {
      return `${bareModel}${variant ? ` (${variant})` : ""} · ${sameProvider.providerName}`
    }
    return currentValue
  }

  const withFallback = (base: ModelOption[], currentValue: string): ModelOption[] => {
    if (!currentValue || base.some((o) => o.value === currentValue)) return base
    return [...base, { value: currentValue, label: fallbackLabel(currentValue) }]
  }

  const intoOptions = createMemo<ModelOption[]>(() => {
    const base: ModelOption[] = [{ value: "", label: language.t("settings.prewalk.intoNone") }, ...targetOptions()]
    return withFallback(base, settings()?.into ?? "")
  })

  const fromOptions = createMemo<ModelOption[]>(() => {
    const base: ModelOption[] = [{ value: "", label: language.t("settings.prewalk.fromDefault") }, ...targetOptions()]
    return withFallback(base, settings()?.from ?? "")
  })

  const autoTargetOptions = createMemo<ModelOption[]>(() => {
    const base: ModelOption[] = [
      { value: "", label: language.t("settings.prewalk.autoTargetSame") },
      { value: "@initial", label: language.t("settings.prewalk.autoTargetInitial") },
      ...targetOptions(),
    ]
    return withFallback(base, settings()?.autoTarget ?? "")
  })

  const autoModeOptions = createMemo(() => [
    { value: "off" as const, label: language.t("settings.prewalk.autoOff") },
    { value: "suggest" as const, label: language.t("settings.prewalk.autoSuggest") },
    { value: "on" as const, label: language.t("settings.prewalk.autoOn") },
    { value: "escalate" as const, label: language.t("settings.prewalk.autoEscalate") },
  ])

  const renderModelOption = (option: ModelOption) => (
    <div class="flex w-full items-center justify-between gap-3">
      <span class="truncate">{option.label}</span>
      <Show when={option.meta}>
        {(meta) => <span class="shrink-0 text-11-regular tabular-nums text-v2-text-text-muted">{meta()}</span>}
      </Show>
    </div>
  )

  const t = language.t
  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{t("settings.prewalk.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.prewalk.description")}</p>
          </div>
          <div class="settings-tab-header-actions">
            {props.headerAction}
            <Show when={settings()}>
              <Button size="small" variant="submit" disabled={busy() || !dirty()} onClick={() => void save()}>
                {t("settings.prewalk.save")}
              </Button>
            </Show>
          </div>
        </div>
      </div>

      <div class="settings-tab-body">
        <Show when={loading() && !settings()}>
          <div class="flex items-center justify-center gap-2 py-12 text-13-regular text-v2-text-text-muted">
            <Loader />
            <span>{t("common.loading")}</span>
          </div>
        </Show>

        <Show when={loadError()}>
          {(err) => (
            <div
              role="alert"
              class="flex items-center justify-between gap-3 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3.5 py-2.5 text-13-regular text-v2-state-fg-danger"
            >
              <span>{err()}</span>
              <Button size="small" variant="outline" onClick={() => void load()}>
                {t("common.retry")}
              </Button>
            </div>
          )}
        </Show>

        <Show when={settings()}>
          {(current) => (
            <div class="flex flex-col gap-6">
              <div class="rounded-lg border-[0.5px] border-v2-border-border-base bg-v2-background-bg-layer-01 px-3.5 py-2.5 text-12-regular text-v2-text-text-muted">
                {t("settings.prewalk.acpNote")}
              </div>
              <section class="settings-section">
                <h3 class="settings-section-title">{t("settings.prewalk.section.rules")}</h3>
                <SettingsList>
                  <SettingsRow title={t("settings.prewalk.enabled")}>
                    <Switch
                      hideLabel
                      checked={current().enabled}
                      disabled={busy()}
                      onChange={(checked) => change({ enabled: checked })}
                    >
                      {t("settings.prewalk.enabled")}
                    </Switch>
                  </SettingsRow>
                  <SettingsRow title={t("settings.prewalk.into")}>
                    <Select
                      appearance="base"
                      class="w-full sm:w-72"
                      disabled={busy()}
                      options={intoOptions()}
                      current={intoOptions().find((o) => o.value === current().into) ?? intoOptions()[0]}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && change({ into: o.value })}
                    >
                      {renderModelOption}
                    </Select>
                  </SettingsRow>
                  <Show when={current().warning}>
                    {(warning) => (
                      <div
                        role="status"
                        class="my-2.5 rounded-lg border-[0.5px] border-v2-state-border-warning bg-v2-background-bg-layer-01 px-3 py-2 text-12-regular text-v2-state-fg-warning"
                      >
                        {warning()}
                      </div>
                    )}
                  </Show>
                  <SettingsRow title={t("settings.prewalk.from")}>
                    <Select
                      appearance="base"
                      class="w-full sm:w-72"
                      disabled={busy()}
                      options={fromOptions()}
                      current={fromOptions().find((o) => o.value === current().from) ?? fromOptions()[0]}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && change({ from: o.value })}
                    >
                      {renderModelOption}
                    </Select>
                  </SettingsRow>
                </SettingsList>
              </section>

              <section class="settings-section">
                <div class="flex flex-col gap-1">
                  <h3 class="settings-section-title">{t("settings.prewalk.section.auto")}</h3>
                  <Show when={current().auto !== "off"}>
                    <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.prewalk.autoHint")}</p>
                  </Show>
                </div>
                <SettingsList>
                  <SettingsRow title={t("settings.prewalk.auto")}>
                    <Select
                      appearance="base"
                      class="w-full sm:w-72"
                      disabled={busy()}
                      options={autoModeOptions()}
                      current={autoModeOptions().find((o) => o.value === current().auto) ?? autoModeOptions()[0]}
                      value={(o) => o.value}
                      label={(o) => o.label}
                      onSelect={(o) => o && change({ auto: o.value })}
                    />
                  </SettingsRow>
                  <Show when={current().auto !== "off"}>
                    <SettingsRow title={t("settings.prewalk.autoTarget")}>
                      <Select
                        appearance="base"
                        class="w-full sm:w-72"
                        disabled={busy()}
                        options={autoTargetOptions()}
                        current={autoTargetOptions().find((o) => o.value === current().autoTarget) ?? autoTargetOptions()[0]}
                        value={(o) => o.value}
                        label={(o) => o.label}
                        onSelect={(o) => o && change({ autoTarget: o.value })}
                      >
                        {renderModelOption}
                      </Select>
                    </SettingsRow>
                    <div
                      class="grid grid-cols-1 gap-3 py-3"
                      classList={{
                        "sm:grid-cols-3": current().auto === "escalate",
                        "sm:grid-cols-2": current().auto !== "escalate",
                      }}
                    >
                      <Field class="min-w-0">
                        <Field.Label>{t("settings.prewalk.threshold")}</Field.Label>
                        <TextInput
                          class="!w-full min-w-0"
                          type="number"
                          numeric
                          min="0.01"
                          max="1"
                          step="0.05"
                          disabled={busy()}
                          value={String(current().threshold)}
                          onInput={(event) => {
                            const v = event.currentTarget.valueAsNumber
                            if (Number.isFinite(v)) change({ threshold: v })
                          }}
                        />
                      </Field>
                      <Field class="min-w-0">
                        <Field.Label>{t("settings.prewalk.judgeTimeout")}</Field.Label>
                        <TextInput
                          class="!w-full min-w-0"
                          type="number"
                          numeric
                          min="1"
                          max="120"
                          disabled={busy()}
                          value={String(current().judgeTimeout)}
                          onInput={(event) => {
                            const v = event.currentTarget.valueAsNumber
                            if (Number.isFinite(v)) change({ judgeTimeout: Math.round(v) })
                          }}
                        />
                      </Field>
                      <Show when={current().auto === "escalate"}>
                        <Field class="min-w-0">
                          <Field.Label>{t("settings.prewalk.escalateTimeoutMs")}</Field.Label>
                          <TextInput
                            class="!w-full min-w-0"
                            type="number"
                            numeric
                            min="100"
                            max="60000"
                            step="100"
                            disabled={busy()}
                            value={String(current().escalateTimeoutMs)}
                            onInput={(event) => {
                              const v = event.currentTarget.valueAsNumber
                              if (Number.isFinite(v)) change({ escalateTimeoutMs: Math.round(v) })
                            }}
                          />
                        </Field>
                      </Show>
                    </div>
                  </Show>
                </SettingsList>
              </section>

              <Show when={current().auto !== "off"}>
                <section class="settings-section">
                  <h3 class="settings-section-title">{t("settings.prewalk.section.judge")}</h3>
                  <SettingsList>
                    <SettingsRow title={t("settings.prewalk.judgeURL")}>
                      <TextInput
                        type="url"
                        class="w-full sm:w-72"
                        disabled={busy()}
                        placeholder="https://api.example.com"
                        value={current().judgeURL}
                        onInput={(event) => change({ judgeURL: event.currentTarget.value })}
                      />
                    </SettingsRow>
                    <SettingsRow title={t("settings.prewalk.judgeModel")}>
                      <TextInput
                        class="w-full sm:w-72"
                        disabled={busy()}
                        value={current().judgeModel}
                        onInput={(event) => change({ judgeModel: event.currentTarget.value })}
                      />
                    </SettingsRow>
                    <SettingsRow title={t("settings.prewalk.judgeKey")}>
                      <div class="flex w-full flex-wrap items-center gap-2 sm:w-72 sm:flex-nowrap">
                        <TextInput
                          type="password"
                          autocomplete="off"
                          class="min-w-0 flex-1"
                          disabled={busy() || clearJudgeKey()}
                          placeholder={current().judgeKeyConfigured ? t("settings.prewalk.judgeKeySet") : ""}
                          value={judgeKey()}
                          onInput={(event) => setJudgeKey(event.currentTarget.value)}
                        />
                        <Show when={current().judgeKeyConfigured}>
                          <Button
                            size="small"
                            variant={clearJudgeKey() ? "warning" : "ghost-muted"}
                            disabled={busy()}
                            onClick={() => {
                              const next = !clearJudgeKey()
                              setClearJudgeKey(next)
                              if (next) setJudgeKey("")
                            }}
                          >
                            {clearJudgeKey()
                              ? t("settings.prewalk.clearingJudgeKey")
                              : t("settings.prewalk.clearJudgeKey")}
                          </Button>
                        </Show>
                      </div>
                    </SettingsRow>
                  </SettingsList>
                </section>
              </Show>
            </div>
          )}
        </Show>
      </div>
    </>
  )
}
