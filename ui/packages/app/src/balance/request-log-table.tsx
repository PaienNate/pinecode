import { createEffect, createMemo, createSignal, For, on, Show } from "solid-js"
import { keepPreviousData, useQuery } from "@tanstack/solid-query"
import { Button } from "@opencode/ui/button"
import { Badge } from "@opencode/ui/badge"
import { useDialog } from "@opencode/ui/context/dialog"
import { Loader } from "@opencode/ui/loader"
import type { RequestLog } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import type { ServerSDK } from "@/runtime/server/client"

type ColumnId =
  | "time"
  | "source"
  | "provider"
  | "model"
  | "cost"
  | "freshInput"
  | "output"
  | "cacheRead"
  | "cacheWrite"
  | "hitRate"
  | "speed"
  | "firstToken"
  | "duration"
  | "statusCode"

const ALL_COLUMNS: readonly {
  id: ColumnId
  labelKey: string
  defaultVisible: boolean
  locked?: boolean
  align?: "left" | "right"
}[] = [
  { id: "time", labelKey: "usage.logs.col.time", defaultVisible: true, locked: true, align: "left" },
  { id: "source", labelKey: "usage.logs.col.source", defaultVisible: true, align: "left" },
  { id: "provider", labelKey: "usage.logs.col.provider", defaultVisible: true, align: "left" },
  { id: "model", labelKey: "usage.logs.col.model", defaultVisible: true, align: "left" },
  { id: "cost", labelKey: "usage.logs.col.cost", defaultVisible: true, align: "right" },
  { id: "freshInput", labelKey: "usage.logs.col.freshInput", defaultVisible: true, align: "right" },
  { id: "output", labelKey: "usage.logs.col.output", defaultVisible: true, align: "right" },
  { id: "cacheRead", labelKey: "usage.logs.col.cacheRead", defaultVisible: true, align: "right" },
  { id: "cacheWrite", labelKey: "usage.logs.col.cacheWrite", defaultVisible: false, align: "right" },
  { id: "hitRate", labelKey: "usage.logs.col.hitRate", defaultVisible: false, align: "right" },
  { id: "speed", labelKey: "usage.logs.col.speed", defaultVisible: true, align: "right" },
  { id: "firstToken", labelKey: "usage.logs.col.firstToken", defaultVisible: true, align: "right" },
  { id: "duration", labelKey: "usage.logs.col.duration", defaultVisible: false, align: "right" },
  { id: "statusCode", labelKey: "usage.logs.col.statusCode", defaultVisible: false, align: "right" },
]

const STATUS_PRESETS = ["", "ok", "error", "429", "400", "500"] as const
const PAGE_SIZES = [25, 50, 100] as const
const STORAGE_KEY = "pinecode.usage.logColumns.v1"

function loadColumnPrefs(): Record<string, boolean> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    return parsed && typeof parsed === "object" ? (parsed as Record<string, boolean>) : {}
  } catch {
    return {}
  }
}

function saveColumnPrefs(prefs: Record<string, boolean>) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(prefs))
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

export function formatLatencyMs(ms: number | null | undefined): string {
  if (ms == null || ms <= 0) return "—"
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)}s`
}

export function formatSpeedTps(tps: number | null | undefined): string {
  if (tps == null || !Number.isFinite(tps) || tps <= 0) return "—"
  return `${tps >= 100 ? Math.round(tps) : tps.toFixed(1)} t/s`
}

export function RequestLogTable(props: {
  sdk: ServerSDK
  from?: string
  to?: string
  timezone: string
  provider?: string
  model?: string
  project?: string
  source?: string
  refreshTick?: number
  onOpenSession?: (sessionID: string) => void
}) {
  const language = useLanguage()
  const dialog = useDialog()

  const [statusFilter, setStatusFilter] = createSignal<string>("")
  const [page, setPage] = createSignal(1)
  const [pageSize, setPageSize] = createSignal<number>(25)
  const [colPrefs, setColPrefs] = createSignal<Record<string, boolean>>(loadColumnPrefs())
  const [colsOpen, setColsOpen] = createSignal(false)
  const [expandedID, setExpandedID] = createSignal<string>()

  // Reset to page 1 whenever upstream filters change.
  createEffect(() => {
    void props.from
    void props.to
    void props.provider
    void props.model
    void props.project
    void props.source
    void statusFilter()
    void pageSize()
    setPage(1)
  })

  const visibleColumns = createMemo(() =>
    ALL_COLUMNS.filter((c) => {
      if (c.locked) return true
      const override = colPrefs()[c.id]
      return typeof override === "boolean" ? override : c.defaultVisible
    }),
  )

  const toggleColumn = (id: ColumnId) => {
    const col = ALL_COLUMNS.find((c) => c.id === id)
    if (!col || col.locked) return
    const current = colPrefs()[id] ?? col.defaultVisible
    const next = { ...colPrefs(), [id]: !current }
    setColPrefs(next)
    saveColumnPrefs(next)
  }

  const queryParams = createMemo(() => ({
    from: props.from,
    to: props.to,
    timezone: props.timezone,
    provider: props.provider,
    model: props.model,
    project: props.project,
    source: props.source,
    status: statusFilter() || undefined,
    page: page(),
    pageSize: pageSize(),
  }))

  const logs = useQuery(() => {
    const filter = queryParams()
    const opts = props.sdk.api.statistics.logs.queryOptions(filter)
    return {
      queryKey: opts.queryKey,
      queryFn: ({ signal }) =>
        props.sdk.api.statistics.logs(filter, {
          signal: AbortSignal.any([signal, AbortSignal.timeout(15_000)]),
        }),
      placeholderData: keepPreviousData,
      retry: false,
      refetchOnMount: "always" as const,
    }
  })

  createEffect(
    on(
      () => props.refreshTick,
      (tick, prev) => {
        if (prev !== undefined && tick !== prev) void logs.refetch()
      },
    ),
  )

  const compactFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { notation: "compact", maximumFractionDigits: 1 }),
  )
  const fullFmt = createMemo(() => new Intl.NumberFormat(language.intl()))
  const usdFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { style: "currency", currency: "USD", maximumFractionDigits: 5 }),
  )
  const timeFmt = createMemo(
    () =>
      new Intl.DateTimeFormat(language.intl(), {
        timeZone: props.timezone,
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        hour12: false,
      }),
  )

  const compactNum = (v: number | null | undefined) => (v == null ? "—" : compactFmt().format(v))
  const fullNum = (v: number | null | undefined) => (v == null ? "—" : fullFmt().format(v))
  const fmtUsd = (v: number | null | undefined) => (v == null ? "—" : usdFmt().format(v))
  const fmtTime = (iso: string) => {
    const ts = Date.parse(iso)
    return Number.isNaN(ts) ? iso : timeFmt().format(new Date(ts))
  }

  const statusLabel = (s: string) => {
    if (s === "") return language.t("usage.recorded.allOption")
    if (s === "ok") return language.t("usage.logs.status.ok")
    if (s === "error") return language.t("usage.logs.status.error")
    return s
  }

  const sourceLabel = (src?: string) => {
    if (!src) return "—"
    const key = `usage.logs.source.${src}` as "usage.logs.source.workbench"
    const translated = language.t(key)
    return translated === key ? src : translated
  }

  const logsData = () => (logs.isPending ? undefined : logs.data)

  const totalPages = createMemo(() => {
    const data = logsData()
    if (!data || data.total <= 0) return 1
    return Math.max(1, Math.ceil(data.total / data.pageSize))
  })

  const openSession = (sessionID: string) => {
    if (!props.onOpenSession) return
    dialog.close()
    props.onOpenSession(sessionID)
  }

  const renderCell = (row: RequestLog, colId: ColumnId) => {
    const isErr = row.statusCode >= 400 || Boolean(row.errorMessage)
    switch (colId) {
      case "time":
        return (
          <div class="flex items-center gap-1.5 whitespace-nowrap font-mono text-11-regular text-v2-text-text-base">
            <span
              class="inline-block h-1.5 w-1.5 shrink-0 rounded-full"
              classList={{
                "bg-v2-state-fg-danger": isErr,
                "bg-v2-state-fg-success": !isErr,
              }}
            />
            <span>{fmtTime(row.at)}</span>
          </div>
        )
      case "source":
        return (
          <span class="truncate text-11-regular text-v2-text-text-muted" title={row.source || ""}>
            {sourceLabel(row.source)}
          </span>
        )
      case "provider":
        return (
          <span class="block max-w-[120px] truncate text-12-regular text-v2-text-text-base" title={row.provider || ""}>
            {row.provider || "—"}
          </span>
        )
      case "model":
        return (
          <span class="block max-w-[165px] truncate font-mono text-11-regular text-v2-text-text-base" title={row.model || ""}>
            {row.model || "—"}
          </span>
        )
      case "cost":
        return (
          <span class="whitespace-nowrap font-medium text-v2-text-text-strong" title={row.costUsd != null ? `$${row.costUsd.toFixed(6)}` : ""}>
            {fmtUsd(row.costUsd)}
          </span>
        )
      case "freshInput":
        return (
          <span title={fullNum(row.freshInputTokens)} class="text-v2-text-text-muted">
            {compactNum(row.freshInputTokens)}
          </span>
        )
      case "output":
        return (
          <span title={fullNum(row.outputTokens)} class="text-v2-text-text-muted">
            {compactNum(row.outputTokens)}
          </span>
        )
      case "cacheRead":
        return (
          <span title={fullNum(row.cachedTokens)} class="text-v2-text-text-muted">
            {row.cachedTokens && row.cachedTokens > 0 ? compactNum(row.cachedTokens) : "—"}
          </span>
        )
      case "cacheWrite":
        return (
          <span title={fullNum(row.cacheCreationTokens)} class="text-v2-text-text-muted">
            {row.cacheCreationTokens && row.cacheCreationTokens > 0 ? compactNum(row.cacheCreationTokens) : "—"}
          </span>
        )
      case "hitRate":
        return (
          <span class="text-v2-text-text-muted">
            {row.cacheHitRate != null && row.cacheHitRate > 0 ? `${Math.round(row.cacheHitRate)}%` : "—"}
          </span>
        )
      case "speed":
        return <span class="whitespace-nowrap text-v2-text-text-muted">{formatSpeedTps(row.speedTps)}</span>
      case "firstToken":
        return <span class="whitespace-nowrap text-v2-text-text-muted">{formatLatencyMs(row.firstTokenMs)}</span>
      case "duration":
        return <span class="whitespace-nowrap text-v2-text-text-muted">{formatLatencyMs(row.durationMs)}</span>
      case "statusCode":
        return (
          <Badge variant={isErr ? "danger" : "subtle"}>
            {row.statusCode || (isErr ? "ERR" : "200")}
          </Badge>
        )
    }
  }

  return (
    <section
      class="flex flex-col overflow-hidden rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base"
      data-testid="statistics-request-logs"
    >
      {/* Toolbar */}
      <div class="flex flex-wrap items-center justify-between gap-2 border-b-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2">
        <div class="flex flex-wrap items-center gap-1">
          <For each={STATUS_PRESETS}>
            {(s) => (
              <Button
                size="small"
                variant={statusFilter() === s ? "neutral" : "ghost-muted"}
                onClick={() => setStatusFilter(s)}
              >
                {statusLabel(s)}
              </Button>
            )}
          </For>
        </div>
        <div class="relative flex flex-wrap items-center gap-1.5">
          <select
            class="h-7 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 text-11-regular text-v2-text-text-base"
            value={pageSize()}
            onChange={(e) => setPageSize(Number(e.currentTarget.value))}
          >
            <For each={PAGE_SIZES}>
              {(sz) => <option value={sz}>{language.t("usage.logs.perPage", { count: sz })}</option>}
            </For>
          </select>
          <Button size="small" variant="outline" onClick={() => setColsOpen((v) => !v)}>
            {language.t("usage.logs.columns")}
          </Button>
          <Button size="small" variant="ghost-muted" disabled={logs.isFetching} onClick={() => void logs.refetch()}>
            {language.t("usage.logs.refresh")}
          </Button>
          <Show when={colsOpen()}>
            <div class="absolute left-0 top-full z-20 mt-1 grid min-w-[200px] max-w-[calc(100vw-2rem)] grid-cols-1 gap-1 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-2 shadow-md sm:left-auto sm:right-0">
              <For each={ALL_COLUMNS.filter((c) => !c.locked)}>
                {(col) => {
                  const checked = () => colPrefs()[col.id] ?? col.defaultVisible
                  return (
                    <label class="flex cursor-pointer items-center gap-2 rounded px-1.5 py-1 text-12-regular text-v2-text-text-base hover:bg-v2-overlay-simple-overlay-hover">
                      <input
                        type="checkbox"
                        checked={checked()}
                        onChange={() => toggleColumn(col.id)}
                      />
                      <span>{language.t(col.labelKey as "usage.logs.col.time")}</span>
                    </label>
                  )
                }}
              </For>
            </div>
          </Show>
        </div>
      </div>

      {/* Body */}
      <Show when={logs.isFetching && !logsData()}>
        <div class="flex justify-center py-8">
          <Loader />
        </div>
      </Show>

      <Show when={logsData()}>
        {(data) => (
          <Show
            when={data().data.length > 0}
            fallback={
              <p class="m-0 py-6 text-center text-12-regular text-v2-text-text-muted">
                {language.t("usage.logs.empty")}
              </p>
            }
          >
            <div class="overflow-x-auto" data-scrollable>
              <table class="w-full border-collapse text-left text-12-regular tabular-nums">
                <thead class="bg-v2-background-bg-layer-01 text-11-regular text-v2-text-text-muted">
                  <tr>
                    <For each={visibleColumns()}>
                      {(col) => (
                        <th
                          class="whitespace-nowrap px-2.5 py-2 font-normal"
                          classList={{ "text-right": col.align === "right" }}
                        >
                          {language.t(col.labelKey as "usage.logs.col.time")}
                        </th>
                      )}
                    </For>
                  </tr>
                </thead>
                <tbody class="divide-y divide-v2-border-border-muted">
                  <For each={data().data}>
                    {(row) => {
                      const isExpanded = () => expandedID() === row.id
                      const isErr = row.statusCode >= 400 || Boolean(row.errorMessage)
                      return (
                        <>
                          <tr
                            class="cursor-pointer transition-colors hover:bg-v2-overlay-simple-overlay-hover"
                            classList={{ "bg-v2-overlay-simple-overlay-hover": isExpanded() }}
                            onClick={() => setExpandedID(isExpanded() ? undefined : row.id)}
                          >
                            <For each={visibleColumns()}>
                              {(col) => (
                                <td
                                  class="px-2.5 py-2"
                                  classList={{ "text-right": col.align === "right" }}
                                >
                                  {renderCell(row, col.id)}
                                </td>
                              )}
                            </For>
                          </tr>
                          <Show when={isExpanded()}>
                            <tr class="bg-v2-background-bg-layer-01">
                              <td colSpan={visibleColumns().length} class="p-0">
                                <div class="sticky left-0 flex max-w-[calc(100vw-40px)] flex-col gap-2.5 px-3 py-3 text-12-regular sm:max-w-none sm:px-3.5">
                                  <div class="flex flex-wrap items-center justify-between gap-2">
                                    <div class="flex min-w-0 flex-wrap items-center gap-2">
                                      <Badge variant={isErr ? "danger" : "subtle"}>
                                        HTTP {row.statusCode || (isErr ? "ERR" : "200")}
                                      </Badge>
                                      <Show when={row.isStreaming}>
                                        <Badge variant="subtle">{language.t("usage.logs.detail.streaming")}</Badge>
                                      </Show>
                                      <Show when={row.reasoning}>
                                        <Badge variant="subtle">{row.reasoning}</Badge>
                                      </Show>
                                      <span class="break-all font-mono text-11-regular text-v2-text-text-faint">{row.id}</span>
                                    </div>
                                    <Show when={props.onOpenSession && row.sessionId}>
                                      {(sid) => (
                                        <Button size="small" variant="outline" onClick={() => openSession(sid())}>
                                          {language.t("usage.logs.detail.openSession")}
                                        </Button>
                                      )}
                                    </Show>
                                  </div>

                                  <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
                                    <div class="rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2.5 py-1.5">
                                      <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.logs.col.freshInput")}</div>
                                      <div class="text-12-medium text-v2-text-text-strong">{fullNum(row.freshInputTokens)}</div>
                                      <Show when={row.inputCostUsd != null}>
                                        <div class="text-11-regular text-v2-text-text-faint">{fmtUsd(row.inputCostUsd)}</div>
                                      </Show>
                                    </div>
                                    <div class="rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2.5 py-1.5">
                                      <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.logs.col.cacheRead")}</div>
                                      <div class="text-12-medium text-v2-text-text-strong">
                                        {fullNum(row.cachedTokens)}
                                        <Show when={row.cacheHitRate != null && row.cacheHitRate > 0}>
                                          <span class="ml-1 text-11-regular text-v2-text-text-muted">
                                            ({Math.round(row.cacheHitRate!)}%)
                                          </span>
                                        </Show>
                                      </div>
                                      <Show when={row.cacheReadCostUsd != null}>
                                        <div class="text-11-regular text-v2-text-text-faint">{fmtUsd(row.cacheReadCostUsd)}</div>
                                      </Show>
                                    </div>
                                    <div class="rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2.5 py-1.5">
                                      <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.logs.col.output")}</div>
                                      <div class="text-12-medium text-v2-text-text-strong">{fullNum(row.outputTokens)}</div>
                                      <Show when={row.outputCostUsd != null}>
                                        <div class="text-11-regular text-v2-text-text-faint">{fmtUsd(row.outputCostUsd)}</div>
                                      </Show>
                                    </div>
                                    <div class="rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2.5 py-1.5">
                                      <div class="text-11-regular text-v2-text-text-muted">{language.t("usage.logs.detail.timing")}</div>
                                      <div class="text-12-medium text-v2-text-text-strong">{formatSpeedTps(row.speedTps)}</div>
                                      <div class="text-11-regular text-v2-text-text-faint">
                                        TTFT {formatLatencyMs(row.firstTokenMs)} · {formatLatencyMs(row.durationMs)}
                                      </div>
                                    </div>
                                  </div>

                                  <Show when={row.errorMessage}>
                                    <pre class="m-0 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle p-2 font-mono text-11-regular text-v2-state-fg-danger">
                                      {row.errorMessage}
                                    </pre>
                                  </Show>
                                </div>
                              </td>
                            </tr>
                          </Show>
                        </>
                      )
                    }}
                  </For>
                </tbody>
              </table>
            </div>

            {/* Pagination Footer */}
            <div class="flex flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2 text-11-regular text-v2-text-text-muted">
              <span>
                {language.t("usage.logs.summary", {
                  total: fullNum(data().total),
                  page: data().page,
                  pages: totalPages(),
                })}
              </span>
              <div class="flex items-center gap-1.5">
                <Button
                  size="small"
                  variant="outline"
                  disabled={page() <= 1 || logs.isFetching}
                  onClick={() => setPage((p) => Math.max(1, p - 1))}
                >
                  {language.t("usage.logs.prev")}
                </Button>
                <Button
                  size="small"
                  variant="outline"
                  disabled={page() >= totalPages() || logs.isFetching}
                  onClick={() => setPage((p) => Math.min(totalPages(), p + 1))}
                >
                  {language.t("usage.logs.next")}
                </Button>
              </div>
            </div>
          </Show>
        )}
      </Show>
    </section>
  )
}
