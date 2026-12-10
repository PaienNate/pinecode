import { createResource, createSignal, For, Show, onCleanup } from "solid-js"
import { Button } from "@opencode/ui/button"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { TextInput } from "@opencode/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"
import type { ServerSDK } from "@/runtime/server/client"

function isoDateOffset(daysAgo: number): string {
  const d = new Date()
  d.setDate(d.getDate() - daysAgo)
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, "0")
  const day = String(d.getDate()).padStart(2, "0")
  return `${y}-${m}-${day}`
}

export function UsageOverview(props: { sdk: ServerSDK }) {
  const language = useLanguage()
  const [fromInput, setFromInput] = createSignal("")
  const [toInput, setToInput] = createSignal("")
  const [period, setPeriod] = createSignal<{ from?: string; to?: string }>({})
  const [activePreset, setActivePreset] = createSignal<"7d" | "30d" | "all" | "custom">("all")
  const [openGroup, setOpenGroup] = createSignal<string | undefined>("providers")

  const abort = new AbortController()
  onCleanup(() => abort.abort())
  const [report, { refetch }] = createResource(period, (filter) =>
    props.sdk.api.statistics.report(
      { ...filter, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone },
      { signal: AbortSignal.any([abort.signal, AbortSignal.timeout(15_000)]) },
    ),
  )

  const applyPreset = (preset: "7d" | "30d" | "all") => {
    setActivePreset(preset)
    if (preset === "all") {
      setFromInput("")
      setToInput("")
      setPeriod({})
      return
    }
    const from = isoDateOffset(preset === "7d" ? 6 : 29)
    const to = isoDateOffset(0)
    setFromInput(from)
    setToInput(to)
    setPeriod({ from, to })
  }

  const number = (value: number | null | undefined) =>
    value == null ? language.t("balance.unknown") : new Intl.NumberFormat(language.intl()).format(value)
  const costs = (value: number | null) =>
    value == null
      ? language.t("balance.unknown")
      : new Intl.NumberFormat(language.intl(), { currency: "USD", style: "currency" }).format(value)

  return (
    <section class="mb-4 flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-3.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="m-0 text-14-medium text-v2-text-text-strong">{language.t("usage.recorded.title")}</h3>
        <div class="flex items-center gap-1">
          <For each={["7d", "30d", "all"] as const}>
            {(preset) => (
              <Button
                size="small"
                variant={activePreset() === preset ? "neutral" : "ghost-muted"}
                disabled={report.loading}
                onClick={() => applyPreset(preset)}
              >
                {language.t(`usage.recorded.preset.${preset}`)}
              </Button>
            )}
          </For>
        </div>
      </div>

      <form
        class="flex flex-wrap items-end gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          setActivePreset("custom")
          setPeriod({ from: fromInput() || undefined, to: toInput() || undefined })
        }}
      >
        <Field class="min-w-[130px] flex-1">
          <Field.Label>{language.t("usage.recorded.from")}</Field.Label>
          <TextInput
            class="!w-full min-w-0"
            type="date"
            appearance="small"
            value={fromInput()}
            onInput={(e) => setFromInput(e.currentTarget.value)}
          />
        </Field>
        <Field class="min-w-[130px] flex-1">
          <Field.Label>{language.t("usage.recorded.to")}</Field.Label>
          <TextInput
            class="!w-full min-w-0"
            type="date"
            appearance="small"
            value={toInput()}
            onInput={(e) => setToInput(e.currentTarget.value)}
          />
        </Field>
        <Button type="submit" size="small" variant="outline" disabled={report.loading}>
          {language.t("usage.recorded.apply")}
        </Button>
      </form>

      <Show when={report.loading && !report.latest}>
        <div class="flex items-center justify-center py-4">
          <Loader />
        </div>
      </Show>

      <Show when={!!report.error}>
        <div
          role="alert"
          class="flex items-center justify-between gap-2 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
        >
          <span>{language.t("usage.recorded.failed")}</span>
          <Button size="small" variant="outline" onClick={() => void refetch()}>
            {language.t("usage.retry")}
          </Button>
        </div>
      </Show>

      <Show when={(report.state === "ready" || report.state === "refreshing") && report.latest}>
        {(view) => {
          const groups = () => [
            {
              key: "providers",
              label: language.t("usage.recorded.providers"),
              entries: view().providers.map((x) => [x.name, x.tokens] as const),
            },
            {
              key: "models",
              label: language.t("usage.recorded.models"),
              entries: view().models.map((x) => [x.name, x.tokens] as const),
            },
            {
              key: "days",
              label: language.t("usage.recorded.days"),
              entries: view().days.map((x) => [x.date, x.totalTokens] as const),
            },
          ]

          return (
            <div class="flex flex-col gap-3">
              <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <div class="rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
                  <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.recorded.requests")}</div>
                  <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                    {number(view().totals.requests)}
                  </div>
                </div>
                <div class="rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
                  <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.recorded.tokens")}</div>
                  <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                    {number(view().totals.totalTokens)}
                  </div>
                </div>
                <div class="rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
                  <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.recorded.estimate")}</div>
                  <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                    {costs(view().totals.costUsd)}
                  </div>
                </div>
              </div>

              <Show
                when={view().totals.requests > 0}
                fallback={
                  <p class="m-0 py-2 text-center text-12-regular text-v2-text-text-muted">
                    {language.t("usage.recorded.empty")}
                  </p>
                }
              >
                <div class="flex flex-col gap-1.5">
                  <For each={groups()}>
                    {(group) => {
                      const maxVal = () => Math.max(1, ...group.entries.map(([, tokens]) => tokens ?? 0))
                      const isOpen = () => openGroup() === group.key
                      return (
                        <Show when={group.entries.length > 0}>
                          <div class="overflow-hidden rounded-md border-[0.5px] border-v2-border-border-muted">
                            <button
                              type="button"
                              class="flex w-full items-center justify-between bg-v2-background-bg-layer-01 px-3 py-2 text-left text-12-medium text-v2-text-text-strong hover:bg-v2-overlay-simple-overlay-hover"
                              aria-expanded={isOpen()}
                              onClick={() => setOpenGroup(isOpen() ? undefined : group.key)}
                            >
                              <span>{group.label}</span>
                              <span class="text-11-regular text-v2-text-text-muted">{group.entries.length}</span>
                            </button>
                            <Show when={isOpen()}>
                              <ul class="m-0 flex list-none flex-col divide-y divide-v2-border-border-muted p-0">
                                <For each={group.entries}>
                                  {([name, tokens]) => (
                                    <li class="flex flex-col gap-1 px-3 py-1.5 text-12-regular">
                                      <div class="flex items-center justify-between gap-2">
                                        <span class="min-w-0 truncate text-v2-text-text-base">{name}</span>
                                        <span class="shrink-0 tabular-nums text-v2-text-text-muted">{number(tokens)}</span>
                                      </div>
                                      <div class="h-1 overflow-hidden rounded-full bg-v2-background-bg-layer-01">
                                        <div
                                          class="h-full rounded-full bg-v2-text-text-accent"
                                          style={{ width: `${Math.max(2, Math.round(((tokens ?? 0) / maxVal()) * 100))}%` }}
                                        />
                                      </div>
                                    </li>
                                  )}
                                </For>
                              </ul>
                            </Show>
                          </div>
                        </Show>
                      )
                    }}
                  </For>
                </div>
              </Show>
            </div>
          )
        }}
      </Show>
    </section>
  )
}
