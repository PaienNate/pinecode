import { createSignal, For, Show } from "solid-js"
import { Button } from "@opencode/ui/button"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import type { Settings } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import type { ServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"

type RateRow = { name: string; input: string; output: string; cached: string }

function ratesOf(settings: Settings): RateRow[] {
  return Object.entries(settings.prices ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, p]) => ({
      name,
      input: String(p.input),
      output: String(p.output),
      cached: String(p.cached ?? p.input),
    }))
}

function zoneOptions(): string[] {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
  const supported = intl.supportedValuesOf?.("timeZone")
  if (supported && supported.length > 0) return supported
  return [
    "UTC",
    "Asia/Shanghai",
    "Asia/Tokyo",
    "Asia/Singapore",
    "America/Los_Angeles",
    "America/New_York",
    "Europe/London",
    "Europe/Berlin",
  ]
}

export function StatisticsSettingsPanel(props: {
  sdk: ServerSDK
  settings: Settings
  knownModels: string[]
  onUpdated: () => void
  onBack: () => void
}) {
  const language = useLanguage()
  const zones = zoneOptions()

  const [enabled, setEnabled] = createSignal(!props.settings.disabled)
  const [timezone, setTimezone] = createSignal(props.settings.timezone ?? "")
  const [rates, setRates] = createSignal<RateRow[]>(ratesOf(props.settings))
  const [saving, setSaving] = createSignal(false)
  const [keepWindow, setKeepWindow] = createSignal<"none" | "30d" | "90d">("none")
  const [confirmClear, setConfirmClear] = createSignal(false)
  const [clearing, setClearing] = createSignal(false)

  const changeRate = (index: number, field: keyof RateRow, value: string) => {
    setRates((prev) => prev.map((row, i) => (i === index ? { ...row, [field]: value } : row)))
  }

  const handleSave = async () => {
    if (saving()) return
    const prices: Record<string, { input: number; output: number; cached: number }> = {}
    for (const row of rates()) {
      const name = row.name.trim()
      const inp = Number(row.input)
      const out = Number(row.output)
      const cached = row.cached.trim() === "" ? inp : Number(row.cached)
      if (
        !name ||
        Object.hasOwn(prices, name) ||
        row.input.trim() === "" ||
        row.output.trim() === "" ||
        !Number.isFinite(inp) ||
        inp < 0 ||
        !Number.isFinite(out) ||
        out < 0 ||
        !Number.isFinite(cached) ||
        cached < 0
      ) {
        showToast({
          variant: "error",
          title: language.t("usage.recorded.settings.invalidPrice"),
        })
        return
      }
      prices[name] = { input: inp, output: out, cached }
    }

    setSaving(true)
    try {
      await props.sdk.api.statistics.settings.update({
        enabled: enabled(),
        timezone: timezone(),
        prices,
      })
      showToast({
        variant: "success",
        title: language.t("usage.recorded.settings.saved"),
      })
      props.onUpdated()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setSaving(false)
    }
  }

  const handleClear = async () => {
    if (clearing()) return
    setClearing(true)
    try {
      await props.sdk.api.statistics.clear({ keep: keepWindow() })
      setConfirmClear(false)
      showToast({
        variant: "success",
        title: language.t("usage.recorded.settings.cleared"),
      })
      props.onUpdated()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setClearing(false)
    }
  }

  return (
    <div class="flex flex-col gap-4" data-testid="statistics-settings-panel">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="m-0 text-14-medium text-v2-text-text-strong">{language.t("usage.recorded.settings")}</h3>
        <Button size="small" variant="ghost-muted" onClick={props.onBack}>
          {language.t("usage.recorded.backToOverview")}
        </Button>
      </div>

      {/* Collect toggle */}
      <div class="flex items-center justify-between gap-4 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3.5 py-3">
        <div class="min-w-0">
          <div class="text-13-medium text-v2-text-text-strong">{language.t("usage.recorded.settings.enable")}</div>
          <div class="mt-0.5 text-12-regular text-v2-text-text-muted">
            {language.t("usage.recorded.settings.enableHint")}
          </div>
        </div>
        <Switch
          hideLabel
          checked={enabled()}
          onChange={setEnabled}
          aria-label={language.t("usage.recorded.settings.enable")}
          data-testid="statistics-enable-switch"
        >
          {language.t("usage.recorded.settings.enable")}
        </Switch>
      </div>

      {/* Timezone */}
      <div class="flex flex-col gap-2 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3.5 py-3">
        <div class="text-13-medium text-v2-text-text-strong">{language.t("usage.recorded.settings.timezone")}</div>
        <div class="text-12-regular text-v2-text-text-muted">{language.t("usage.recorded.settings.timezoneHint")}</div>
        <select
          class="mt-1 h-8 w-full max-w-[320px] rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2.5 text-12-regular text-v2-text-text-base"
          value={timezone()}
          onChange={(e) => setTimezone(e.currentTarget.value)}
          data-testid="statistics-timezone-select"
        >
          <option value="">{language.t("usage.recorded.settings.timezoneBrowser")}</option>
          <For each={zones}>{(z) => <option value={z}>{z}</option>}</For>
        </select>
      </div>

      {/* Custom model prices */}
      <div class="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-3 sm:px-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="min-w-0 flex-1">
            <div class="text-13-medium text-v2-text-text-strong">{language.t("usage.recorded.settings.prices")}</div>
            <div class="mt-0.5 text-12-regular text-v2-text-text-muted">
              {language.t("usage.recorded.settings.pricesHint")}
            </div>
          </div>
          <Button
            size="small"
            variant="outline"
            class="shrink-0"
            onClick={() => setRates((prev) => [...prev, { name: "", input: "", output: "", cached: "" }])}
          >
            {language.t("usage.recorded.settings.addPrice")}
          </Button>
        </div>

        <datalist id="statistics-known-models">
          <For each={props.knownModels}>{(m) => <option value={m} />}</For>
        </datalist>

        <For each={rates()}>
          {(row, idx) => (
            <div class="grid grid-cols-3 gap-2 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-2.5 sm:grid-cols-[1.8fr_1fr_1fr_1fr_auto] sm:items-end">
              <Field class="col-span-3 min-w-0 sm:col-span-1">
                <Field.Label>{language.t("usage.recorded.models")}</Field.Label>
                <input
                  class="h-8 w-full min-w-0 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-2 text-12-regular text-v2-text-text-base"
                  list="statistics-known-models"
                  placeholder={language.t("usage.recorded.settings.modelPlaceholder")}
                  value={row.name}
                  onInput={(e) => changeRate(idx(), "name", e.currentTarget.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>{language.t("usage.recorded.input")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  type="number"
                  min="0"
                  step="any"
                  appearance="small"
                  value={row.input}
                  onInput={(e) => changeRate(idx(), "input", e.currentTarget.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>{language.t("usage.recorded.output")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  type="number"
                  min="0"
                  step="any"
                  appearance="small"
                  value={row.output}
                  onInput={(e) => changeRate(idx(), "output", e.currentTarget.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>{language.t("usage.recorded.cached")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  type="number"
                  min="0"
                  step="any"
                  appearance="small"
                  value={row.cached}
                  onInput={(e) => changeRate(idx(), "cached", e.currentTarget.value)}
                />
              </Field>
              <Button
                size="small"
                variant="ghost-danger"
                class="col-span-3 justify-self-end sm:col-span-1 sm:justify-self-auto"
                onClick={() => setRates((prev) => prev.filter((_, j) => j !== idx()))}
              >
                {language.t("usage.recorded.settings.removePrice")}
              </Button>
            </div>
          )}
        </For>

        <div class="flex justify-end pt-1">
          <Button size="small" variant="neutral" disabled={saving()} onClick={() => void handleSave()}>
            <Show when={saving()}>
              <Loader />
            </Show>
            {language.t("usage.recorded.settings.save")}
          </Button>
        </div>
      </div>

      {/* Clear statistics */}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg border-[0.5px] border-v2-state-border-danger/40 bg-v2-background-bg-layer-01 px-3.5 py-3">
        <div class="min-w-0">
          <div class="text-13-medium text-v2-text-text-strong">{language.t("usage.recorded.settings.clearHeading")}</div>
          <div class="mt-0.5 text-12-regular text-v2-text-text-muted">
            {language.t("usage.recorded.settings.clearHint")}
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <select
            class="h-8 max-w-full min-w-0 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base"
            value={keepWindow()}
            onChange={(e) => {
              setKeepWindow(e.currentTarget.value as "none" | "30d" | "90d")
              setConfirmClear(false)
            }}
          >
            <option value="none">{language.t("usage.recorded.settings.keepNone")}</option>
            <option value="30d">{language.t("usage.recorded.settings.keep30d")}</option>
            <option value="90d">{language.t("usage.recorded.settings.keep90d")}</option>
          </select>
          <Show
            when={confirmClear()}
            fallback={
              <Button size="small" variant="ghost-danger" onClick={() => setConfirmClear(true)}>
                {language.t("usage.recorded.settings.clearHeading")}
              </Button>
            }
          >
            <Button size="small" variant="danger" disabled={clearing()} onClick={() => void handleClear()}>
              <Show when={clearing()}>
                <Loader />
              </Show>
              {language.t("usage.recorded.settings.clearConfirm")}
            </Button>
            <Button size="small" variant="ghost-muted" onClick={() => setConfirmClear(false)}>
              {language.t("common.cancel")}
            </Button>
          </Show>
        </div>
      </div>
    </div>
  )
}
