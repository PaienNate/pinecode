import { createMemo, createSignal, For, Show } from "solid-js"
import { keepPreviousData, useQuery } from "@tanstack/solid-query"
import { Button } from "@opencode/ui/button"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { TextInput } from "@opencode/ui/text-input"
import type { Breakdown, StatisticsPageBody } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import type { ServerSDK } from "@/runtime/server/client"
import { ActivityCalendar, type CalendarMode } from "./activity-calendar"
import { formatLatencyMs, formatSpeedTps, RequestLogTable } from "./request-log-table"
import { RichStatsTable } from "./stats-tables"
import { StatisticsSettingsPanel } from "./statistics-settings"

type PeriodPreset = "today" | "7d" | "30d" | "year" | "all" | "custom"
type DetailViewTab = "logs" | "providers" | "models" | "daily"

function browserTimezone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"
}

function isoDateInZone(tz: string, daysAgo = 0): string {
  const today = new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date())
  if (daysAgo === 0) return today
  const d = new Date(`${today}T12:00:00Z`)
  d.setUTCDate(d.getUTCDate() - daysAgo)
  return d.toISOString().slice(0, 10)
}

function formatDuration(ms: number | null | undefined, locale: string): string {
  if (ms == null || ms <= 0) return "—"
  const zh = locale.toLowerCase().startsWith("zh")
  if (ms < 60_000) {
    const s = Math.max(1, Math.floor(ms / 1000))
    return zh ? `${s} 秒` : `${s}s`
  }
  if (ms < 3_600_000) {
    const m = Math.floor(ms / 60_000)
    return zh ? `${m} 分钟` : `${m}m`
  }
  const h = Math.floor(ms / 3_600_000)
  const m = Math.floor((ms % 3_600_000) / 60_000)
  return zh ? `${h} 小时 ${m} 分` : `${h}h ${m}m`
}

function exportStatisticsFile(data: StatisticsPageBody, format: "csv" | "json") {
  const cell = (v: string | number | null | undefined) => `"${String(v ?? "").replaceAll('"', '""')}"`
  const content =
    format === "json"
      ? JSON.stringify({ report: data.report, allTime: data.allTime }, null, 2) + "\n"
      : [
          [
            "date",
            "timezone",
            "requests",
            "input_tokens",
            "output_tokens",
            "cached_tokens",
            "total_tokens",
            "cost_usd",
          ],
          ...data.report.days.map((d) => [
            d.date,
            data.report.timezone,
            d.requests,
            d.inputTokens ?? "",
            d.outputTokens ?? "",
            d.cachedTokens ?? "",
            d.totalTokens ?? "",
            d.costUsd == null ? "" : d.costUsd.toFixed(6),
          ]),
        ]
          .map((row) => row.map(cell).join(","))
          .join("\r\n")

  const url = URL.createObjectURL(
    new Blob([content], {
      type: format === "csv" ? "text/csv;charset=utf-8" : "application/json",
    }),
  )
  const a = document.createElement("a")
  a.href = url
  a.download = `pinecode-statistics.${format}`
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function UsageOverview(props: { sdk: ServerSDK; onOpenSession?: (sessionID: string) => void }) {
  const language = useLanguage()
  const tz = browserTimezone()

  const [activePreset, setActivePreset] = createSignal<PeriodPreset>("30d")
  const [fromInput, setFromInput] = createSignal(isoDateInZone(tz, 29))
  const [toInput, setToInput] = createSignal(isoDateInZone(tz, 0))
  const [customFrom, setCustomFrom] = createSignal("")
  const [customTo, setCustomTo] = createSignal("")

  const [providerFilter, setProviderFilter] = createSignal("")
  const [modelFilter, setModelFilter] = createSignal("")
  const [projectFilter, setProjectFilter] = createSignal("")
  const [sourceFilter, setSourceFilter] = createSignal("")

  const [filtersOpen, setFiltersOpen] = createSignal(false)
  const [settingsOpen, setSettingsOpen] = createSignal(false)
  const [calendarMode, setCalendarMode] = createSignal<CalendarMode>("days")
  const [detailTab, setDetailTab] = createSignal<DetailViewTab>("logs")
  const [refreshTick, setRefreshTick] = createSignal(0)

  const queryParams = createMemo(() => {
    const preset = activePreset()
    let from: string | undefined
    let to: string | undefined
    if (preset === "today") {
      from = isoDateInZone(tz, 0)
      to = from
    } else if (preset === "7d") {
      from = isoDateInZone(tz, 6)
      to = isoDateInZone(tz, 0)
    } else if (preset === "30d") {
      from = isoDateInZone(tz, 29)
      to = isoDateInZone(tz, 0)
    } else if (preset === "year") {
      from = isoDateInZone(tz, 364)
      to = isoDateInZone(tz, 0)
    } else if (preset === "custom") {
      from = customFrom() || undefined
      to = customTo() || undefined
    }
    return {
      from,
      to,
      timezone: tz,
      provider: providerFilter() || undefined,
      model: modelFilter() || undefined,
      project: projectFilter() || undefined,
      source: sourceFilter() || undefined,
    }
  })

  const page = useQuery(() => {
    const filter = queryParams()
    const opts = props.sdk.api.statistics.page.queryOptions(filter)
    return {
      queryKey: opts.queryKey,
      queryFn: ({ signal }) =>
        props.sdk.api.statistics.page(filter, {
          signal: AbortSignal.any([signal, AbortSignal.timeout(15_000)]),
        }),
      placeholderData: keepPreviousData,
      retry: false,
      refetchOnMount: "always" as const,
    }
  })

  const activeFilterCount = createMemo(
    () => [providerFilter(), modelFilter(), projectFilter(), sourceFilter()].filter(Boolean).length,
  )

  const clearFilters = () => {
    setProviderFilter("")
    setModelFilter("")
    setProjectFilter("")
    setSourceFilter("")
  }

  const applyPreset = (preset: Exclude<PeriodPreset, "custom">) => {
    setActivePreset(preset)
    if (preset === "all") {
      setFromInput("")
      setToInput("")
      return
    }
    const days = preset === "today" ? 0 : preset === "7d" ? 6 : preset === "30d" ? 29 : 364
    setFromInput(isoDateInZone(tz, days))
    setToInput(isoDateInZone(tz, 0))
  }

  const compactFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { notation: "compact", maximumFractionDigits: 1 }),
  )
  const fullFmt = createMemo(() => new Intl.NumberFormat(language.intl()))
  const usdFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { style: "currency", currency: "USD", maximumFractionDigits: 4 }),
  )

  const compactNum = (v: number | null | undefined) => (v == null ? "—" : compactFmt().format(v))
  const fullNum = (v: number | null | undefined) => (v == null ? "—" : fullFmt().format(v))
  const formatUsd = (v: number | null | undefined) => (v == null ? "—" : usdFmt().format(v))

  const projectLabel = (id: string, names?: Record<string, string>) => {
    const label = names?.[id]
    if (label) return label
    return id.length > 14 ? `${id.slice(0, 10)}…` : id
  }

  const BreakdownCard = (cardProps: {
    title: string
    rows: Breakdown[]
    labelOf?: (name: string) => string
    activeValue?: string
    onSelect?: (name: string) => void
  }) => {
    const maxVal = createMemo(() =>
      Math.max(1, ...cardProps.rows.map((r) => (r.tokens ?? 0) || r.count || 0)),
    )
    return (
      <Show when={cardProps.rows.length > 0}>
        <section class="flex flex-col overflow-hidden rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base">
          <div class="flex items-center justify-between border-b-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
            <h4 class="m-0 text-12-medium text-v2-text-text-strong">{cardProps.title}</h4>
            <span class="text-11-regular text-v2-text-text-muted">{cardProps.rows.length}</span>
          </div>
          <ul class="m-0 flex list-none flex-col divide-y divide-v2-border-border-muted p-0">
            <For each={cardProps.rows.slice(0, 12)}>
              {(row) => {
                const value = () => (row.tokens ?? 0) || row.count
                const pct = () => Math.max(2, Math.round((value() / maxVal()) * 100))
                const label = () => (cardProps.labelOf ? cardProps.labelOf(row.name) : row.name)
                const selected = () => cardProps.activeValue === row.name
                return (
                  <li
                    class="flex flex-col gap-1 px-3 py-1.5 text-12-regular transition-colors"
                    classList={{
                      "cursor-pointer hover:bg-v2-overlay-simple-overlay-hover": Boolean(cardProps.onSelect),
                      "bg-v2-overlay-simple-overlay-hover": selected(),
                    }}
                    onClick={() => cardProps.onSelect?.(selected() ? "" : row.name)}
                    title={row.name}
                  >
                    <div class="flex items-center justify-between gap-2">
                      <span class="min-w-0 truncate text-v2-text-text-base">{label()}</span>
                      <span class="shrink-0 tabular-nums text-v2-text-text-muted">
                        {row.tokens != null ? compactNum(row.tokens) : "—"}
                        <Show when={row.count > 0}>
                          <span class="ml-1.5 text-11-regular text-v2-text-text-faint">({fullNum(row.count)})</span>
                        </Show>
                      </span>
                    </div>
                    <div class="h-1 overflow-hidden rounded-full bg-v2-background-bg-layer-01">
                      <div class="h-full rounded-full bg-v2-text-text-accent" style={{ width: `${pct()}%` }} />
                    </div>
                  </li>
                )
              }}
            </For>
          </ul>
        </section>
      </Show>
    )
  }

  const pageData = () => (page.isPending ? undefined : page.data)

  const sourceLabel = (src: string) => {
    if (!src) return "—"
    const key = `usage.logs.source.${src}` as "usage.logs.source.workbench"
    const translated = language.t(key)
    return translated === key ? src : translated
  }

  return (
    <div class="flex flex-col gap-3.5" data-testid="statistics-dashboard">
      <Show when={page.isFetching && !pageData()}>
        <div class="flex items-center justify-center py-8">
          <Loader />
        </div>
      </Show>

      <Show when={!!page.error}>
        <div
          role="alert"
          class="flex items-center justify-between gap-2 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
        >
          <span>{language.t("usage.recorded.failed")}</span>
          <Button size="small" variant="outline" onClick={() => void page.refetch()}>
            {language.t("usage.retry")}
          </Button>
        </div>
      </Show>

      <Show when={pageData()}>
        {(view) => (
          <Show
            when={!settingsOpen()}
            fallback={
              <StatisticsSettingsPanel
                sdk={props.sdk}
                settings={view().settings}
                knownModels={view().allTime.models.map((m) => m.name)}
                onUpdated={() => void page.refetch()}
                onBack={() => setSettingsOpen(false)}
              />
            }
          >
            {/* Disabled collection notice */}
            <Show when={view().settings.disabled}>
              <div class="rounded-md border-[0.5px] border-v2-state-border-warning bg-v2-state-bg-warning-subtle px-3 py-2 text-12-regular text-v2-state-fg-warning">
                {language.t("usage.recorded.disabledNotice")}
              </div>
            </Show>

            {/* Period presets & toolbar actions */}
            <div class="pine-stats-toolbar">
              <div class="pine-stats-presets" data-testid="statistics-presets">
                <For each={["today", "7d", "30d", "year", "all"] as const}>
                  {(preset) => (
                    <Button
                      size="small"
                      variant={activePreset() === preset ? "neutral" : "ghost-muted"}
                      disabled={page.isFetching}
                      onClick={() => applyPreset(preset)}
                    >
                      {language.t(`usage.recorded.preset.${preset}`)}
                    </Button>
                  )}
                </For>
                <Button
                  size="small"
                  variant={activePreset() === "custom" ? "neutral" : "ghost-muted"}
                  disabled={page.isFetching}
                  onClick={() => setActivePreset("custom")}
                >
                  {language.t("usage.recorded.preset.custom")}
                </Button>
              </div>

              <div class="flex flex-wrap items-center gap-1.5">
                <Button
                  size="small"
                  variant={filtersOpen() || activeFilterCount() > 0 ? "neutral" : "outline"}
                  data-action="statistics-toggle-filters"
                  onClick={() => setFiltersOpen((v) => !v)}
                >
                  {language.t("usage.recorded.filters")}
                  <Show when={activeFilterCount() > 0}> ({activeFilterCount()})</Show>
                </Button>
                <Button
                  size="small"
                  variant="outline"
                  data-action="statistics-export-csv"
                  onClick={() => exportStatisticsFile(view(), "csv")}
                >
                  {language.t("usage.recorded.exportCsv")}
                </Button>
                <Button
                  size="small"
                  variant="outline"
                  data-action="statistics-export-json"
                  onClick={() => exportStatisticsFile(view(), "json")}
                >
                  {language.t("usage.recorded.exportJson")}
                </Button>
                <Button
                  size="small"
                  variant="outline"
                  data-action="statistics-open-settings"
                  onClick={() => setSettingsOpen(true)}
                >
                  {language.t("usage.recorded.settings")}
                </Button>
              </div>
            </div>

            {/* Custom date form */}
            <Show when={activePreset() === "custom"}>
              <form
                class="flex flex-wrap items-end gap-2 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3"
                onSubmit={(e) => {
                  e.preventDefault()
                  setCustomFrom(fromInput())
                  setCustomTo(toInput())
                }}
              >
                <Field class="min-w-[140px] flex-1">
                  <Field.Label>{language.t("usage.recorded.from")}</Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    type="date"
                    appearance="small"
                    value={fromInput()}
                    onInput={(e) => setFromInput(e.currentTarget.value)}
                  />
                </Field>
                <Field class="min-w-[140px] flex-1">
                  <Field.Label>{language.t("usage.recorded.to")}</Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    type="date"
                    appearance="small"
                    value={toInput()}
                    onInput={(e) => setToInput(e.currentTarget.value)}
                  />
                </Field>
                <Button type="submit" size="small" variant="neutral" class="w-full sm:w-auto" disabled={page.isFetching}>
                  {language.t("usage.recorded.apply")}
                </Button>
              </form>
            </Show>

            {/* Multi-dimension filters */}
            <Show when={filtersOpen() || activeFilterCount() > 0}>
              <div
                class="grid grid-cols-1 gap-2 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3 sm:grid-cols-2 lg:grid-cols-4"
                data-testid="statistics-filters"
              >
                <label class="flex flex-col gap-1 text-11-regular text-v2-text-text-muted">
                  <span>{language.t("usage.recorded.providers")}</span>
                  <select
                    class="h-8 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base"
                    value={providerFilter()}
                    onChange={(e) => setProviderFilter(e.currentTarget.value)}
                  >
                    <option value="">{language.t("usage.recorded.allOption")}</option>
                    <For each={view().allTime.providers}>{(p) => <option value={p.name}>{p.name}</option>}</For>
                  </select>
                </label>

                <label class="flex flex-col gap-1 text-11-regular text-v2-text-text-muted">
                  <span>{language.t("usage.recorded.models")}</span>
                  <select
                    class="h-8 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base"
                    value={modelFilter()}
                    onChange={(e) => setModelFilter(e.currentTarget.value)}
                  >
                    <option value="">{language.t("usage.recorded.allOption")}</option>
                    <For each={view().allTime.models}>{(m) => <option value={m.name}>{m.name}</option>}</For>
                  </select>
                </label>

                <label class="flex flex-col gap-1 text-11-regular text-v2-text-text-muted">
                  <span>{language.t("usage.recorded.projects")}</span>
                  <select
                    class="h-8 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base"
                    value={projectFilter()}
                    onChange={(e) => setProjectFilter(e.currentTarget.value)}
                  >
                    <option value="">{language.t("usage.recorded.allOption")}</option>
                    <For each={view().allTime.projects}>
                      {(p) => <option value={p.name}>{projectLabel(p.name, view().projectNames)}</option>}
                    </For>
                  </select>
                </label>

                <label class="flex flex-col gap-1 text-11-regular text-v2-text-text-muted">
                  <span>{language.t("usage.recorded.sources")}</span>
                  <select
                    class="h-8 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base"
                    value={sourceFilter()}
                    onChange={(e) => setSourceFilter(e.currentTarget.value)}
                  >
                    <option value="">{language.t("usage.recorded.allOption")}</option>
                    <For each={view().allTime.sources}>{(s) => <option value={s.name}>{sourceLabel(s.name)}</option>}</For>
                  </select>
                </label>

                <Show when={activeFilterCount() > 0}>
                  <div class="col-span-full flex justify-end">
                    <Button size="small" variant="ghost-muted" onClick={clearFilters}>
                      {language.t("usage.recorded.clearFilters")}
                    </Button>
                  </div>
                </Show>
              </div>
            </Show>

            {/* Summary KPI Cards */}
            {(() => {
              const t = () => view().report.totals
              const today = () => view().today
              const cachePct = () => {
                if (t().cacheHitRate > 0) return Math.round(t().cacheHitRate)
                const inp = t().inputTokens ?? 0
                const cached = t().cachedTokens ?? 0
                if (inp <= 0 || cached <= 0) return null
                return Math.min(100, Math.round((cached / inp) * 100))
              }
              return (
                <div class="pine-stats-kpis" data-testid="statistics-kpi-grid">
                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.recorded.estimate")}</div>
                    <div class="pine-stats-kpi-value">{formatUsd(t().costUsd)}</div>
                    <div class="pine-stats-kpi-sub">
                      {language.t("usage.recorded.todayCost", { cost: formatUsd(today()?.costUsd ?? 0) })}
                      <Show when={t().unpricedCalls > 0}>
                        {" · "}
                        {language.t("usage.recorded.unpriced", { count: t().unpricedCalls })}
                      </Show>
                    </div>
                  </div>

                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.recorded.tokens")}</div>
                    <div class="pine-stats-kpi-value" title={fullNum(t().totalTokens)}>
                      {compactNum(t().totalTokens)}
                    </div>
                    <div class="pine-stats-kpi-sub">
                      {language.t("usage.logs.col.freshInput")} {compactNum(t().freshInputTokens ?? t().inputTokens)} ·{" "}
                      {language.t("usage.recorded.output")} {compactNum(t().outputTokens)}
                      <Show when={cachePct() != null}>
                        {" · "}
                        {language.t("usage.recorded.cacheHit", { percent: cachePct()! })}
                      </Show>
                    </div>
                  </div>

                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.recorded.calls")}</div>
                    <div class="pine-stats-kpi-value">{fullNum(t().calls)}</div>
                    <div class="pine-stats-kpi-sub">
                      <Show when={t().calls > 0} fallback={`${language.t("usage.recorded.chats")} ${fullNum(t().chats)}`}>
                        {language.t("usage.stats.successRateSub", { rate: t().successRate.toFixed(1) })}
                        <Show when={t().failedCalls > 0}>
                          {" · "}
                          {language.t("usage.stats.failedCalls", { count: t().failedCalls })}
                        </Show>
                      </Show>
                    </div>
                  </div>

                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.stats.speedAndTtft")}</div>
                    <div class="pine-stats-kpi-value">{formatSpeedTps(t().avgSpeedTps)}</div>
                    <div class="pine-stats-kpi-sub">
                      {language.t("usage.stats.medianTtft", { value: formatLatencyMs(t().medianFirstTokenMs) })}
                    </div>
                  </div>

                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.recorded.activeTime")}</div>
                    <div class="pine-stats-kpi-value">{formatDuration(t().activeMs, language.intl())}</div>
                    <div class="pine-stats-kpi-sub">
                      <Show when={(t().longestMs ?? 0) > 0} fallback={`${language.t("usage.recorded.chats")} ${fullNum(t().chats)}`}>
                        {language.t("usage.recorded.longestTurn", {
                          duration: formatDuration(t().longestMs, language.intl()),
                        })}
                      </Show>
                    </div>
                  </div>

                  <div class="pine-stats-kpi">
                    <div class="pine-stats-kpi-label">{language.t("usage.recorded.streak")}</div>
                    <div class="pine-stats-kpi-value">{view().allTime.totals.currentStreak}</div>
                    <div class="pine-stats-kpi-sub">
                      {language.t("usage.recorded.streakDetail", {
                        current: view().allTime.totals.currentStreak,
                        longest: view().allTime.totals.longestStreak,
                      })}
                      <Show when={(t().maxDailyTokens ?? 0) > 0}>
                        {" · "}
                        {compactNum(t().maxDailyTokens)}
                      </Show>
                    </div>
                  </div>
                </div>
              )
            })()}

            {/* Activity Calendar / Trend Chart */}
            <section class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-3">
              <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
                <span class="text-12-medium text-v2-text-text-strong">
                  {language.t("usage.recorded.calendar.yearCaption")}
                </span>
                <div class="flex flex-wrap items-center gap-1">
                  <For each={["days", "weeks", "cumulative"] as const}>
                    {(m) => (
                      <Button
                        size="small"
                        variant={calendarMode() === m ? "neutral" : "ghost-muted"}
                        onClick={() => setCalendarMode(m)}
                      >
                        {language.t(`usage.recorded.calendar.${m}`)}
                      </Button>
                    )}
                  </For>
                </div>
              </div>
              <ActivityCalendar
                days={activeFilterCount() > 0 ? view().report.days : view().allTime.days}
                timezone={view().report.timezone || tz}
                mode={calendarMode()}
              />
            </section>

            {/* Sub-tabs: Request Logs / Provider Stats / Model Stats / Daily & Breakdowns */}
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="pine-stats-presets" role="tablist" data-testid="statistics-detail-tabs">
                <For each={["logs", "providers", "models", "daily"] as const}>
                  {(tabKey) => (
                    <Button
                      size="small"
                      variant={detailTab() === tabKey ? "neutral" : "ghost-muted"}
                      onClick={() => setDetailTab(tabKey)}
                    >
                      {language.t(`usage.stats.tab.${tabKey}`)}
                    </Button>
                  )}
                </For>
              </div>
              <Button
                size="small"
                variant="ghost-muted"
                onClick={() => {
                  setRefreshTick((n) => n + 1)
                  void page.refetch()
                }}
              >
                {language.t("usage.logs.refresh")}
              </Button>
            </div>

            <Show when={detailTab() === "logs"}>
              <RequestLogTable
                sdk={props.sdk}
                from={queryParams().from}
                to={queryParams().to}
                timezone={view().report.timezone || tz}
                provider={queryParams().provider}
                model={queryParams().model}
                project={queryParams().project}
                source={queryParams().source}
                refreshTick={refreshTick()}
                onOpenSession={props.onOpenSession}
              />
            </Show>

            <Show when={detailTab() === "providers"}>
              <RichStatsTable
                rows={view().report.providerStats ?? []}
                nameHeader={language.t("usage.logs.col.provider")}
                activeName={providerFilter()}
                onSelect={setProviderFilter}
                emptyText={language.t("usage.recorded.empty")}
                testId="statistics-provider-stats"
              />
            </Show>

            <Show when={detailTab() === "models"}>
              <RichStatsTable
                rows={view().report.modelStats ?? []}
                nameHeader={language.t("usage.logs.col.model")}
                activeName={modelFilter()}
                onSelect={setModelFilter}
                emptyText={language.t("usage.recorded.empty")}
                testId="statistics-model-stats"
              />
            </Show>

            <Show when={detailTab() === "daily"}>
              {/* Daily Detail Table */}
              <Show
                when={view().report.days.length > 0}
                fallback={
                  <p class="m-0 py-4 text-center text-12-regular text-v2-text-text-muted">
                    {language.t("usage.recorded.empty")}
                  </p>
                }
              >
                <section
                  class="overflow-hidden rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base"
                  data-testid="statistics-daily-table"
                >
                  <div class="flex items-center justify-between border-b-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
                    <h4 class="m-0 text-12-medium text-v2-text-text-strong">{language.t("usage.recorded.days")}</h4>
                    <span class="text-11-regular text-v2-text-text-muted">{view().report.days.length}</span>
                  </div>
                  <div class="overflow-x-auto" data-scrollable>
                    <table class="w-full border-collapse text-left text-12-regular tabular-nums">
                      <thead class="bg-v2-background-bg-layer-01 text-11-regular text-v2-text-text-muted">
                        <tr>
                          <th class="whitespace-nowrap px-3 py-2 font-normal sm:px-3.5">{language.t("usage.recorded.date")}</th>
                          <th class="whitespace-nowrap px-2.5 py-2 text-right font-normal">{language.t("usage.recorded.requests")}</th>
                          <th class="whitespace-nowrap px-2.5 py-2 text-right font-normal">{language.t("usage.recorded.input")}</th>
                          <th class="whitespace-nowrap px-2.5 py-2 text-right font-normal">{language.t("usage.recorded.output")}</th>
                          <th class="whitespace-nowrap px-2.5 py-2 text-right font-normal">{language.t("usage.recorded.cached")}</th>
                          <th class="whitespace-nowrap px-2.5 py-2 text-right font-normal">{language.t("usage.recorded.tokens")}</th>
                          <th class="whitespace-nowrap px-3 py-2 text-right font-normal sm:px-3.5">{language.t("usage.recorded.cost")}</th>
                        </tr>
                      </thead>
                      <tbody class="divide-y divide-v2-border-border-muted">
                        <For each={[...view().report.days].reverse()}>
                          {(day) => (
                            <tr class="hover:bg-v2-overlay-simple-overlay-hover">
                              <td class="whitespace-nowrap px-3 py-2 font-mono text-12-regular text-v2-text-text-base sm:px-3.5">{day.date}</td>
                              <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">{fullNum(day.requests)}</td>
                              <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted" title={fullNum(day.inputTokens)}>
                                {compactNum(day.inputTokens)}
                              </td>
                              <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted" title={fullNum(day.outputTokens)}>
                                {compactNum(day.outputTokens)}
                              </td>
                              <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted" title={fullNum(day.cachedTokens)}>
                                {compactNum(day.cachedTokens)}
                              </td>
                              <td
                                class="whitespace-nowrap px-2.5 py-2 text-right font-medium text-v2-text-text-strong"
                                title={fullNum(day.totalTokens)}
                              >
                                {compactNum(day.totalTokens)}
                              </td>
                              <td class="whitespace-nowrap px-3 py-2 text-right text-v2-text-text-muted sm:px-3.5">{formatUsd(day.costUsd)}</td>
                            </tr>
                          )}
                        </For>
                      </tbody>
                    </table>
                  </div>
                </section>

                {/* Multi-dimension Breakdown Grid */}
                <div class="pine-stats-breakdowns" data-testid="statistics-breakdowns">
                  <BreakdownCard
                    title={language.t("usage.recorded.projects")}
                    rows={view().report.projects}
                    labelOf={(id) => projectLabel(id, view().projectNames)}
                    activeValue={projectFilter()}
                    onSelect={setProjectFilter}
                  />
                  <BreakdownCard
                    title={language.t("usage.recorded.sources")}
                    rows={view().report.sources}
                    labelOf={sourceLabel}
                    activeValue={sourceFilter()}
                    onSelect={setSourceFilter}
                  />
                  <BreakdownCard
                    title={language.t("usage.recorded.reasoning")}
                    rows={view().report.reasoning}
                  />
                  <BreakdownCard
                    title={language.t("usage.recorded.skills")}
                    rows={view().report.skills}
                  />
                </div>
              </Show>
            </Show>
          </Show>
        )}
      </Show>
    </div>
  )
}
