import { createMemo, createSignal, For, Show } from "solid-js"
import type { ModelStat, ProviderStat } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import { formatLatencyMs, formatSpeedTps } from "./request-log-table"

type RichStatRow = ProviderStat | ModelStat
type SortKey = "name" | "calls" | "successRate" | "totalTokens" | "cacheHitRate" | "medianFirstTokenMs" | "avgSpeedTps" | "costUsd" | "avgCostPerCall"

export function RichStatsTable(props: {
  rows: RichStatRow[]
  nameHeader: string
  activeName?: string
  onSelect?: (name: string) => void
  emptyText: string
  testId?: string
}) {
  const language = useLanguage()
  const [sortKey, setSortKey] = createSignal<SortKey>("costUsd")
  const [sortDesc, setSortDesc] = createSignal(true)

  const toggleSort = (key: SortKey) => {
    if (sortKey() === key) {
      setSortDesc((v) => !v)
    } else {
      setSortKey(key)
      setSortDesc(key !== "name")
    }
  }

  const sorted = createMemo(() => {
    const key = sortKey()
    const desc = sortDesc()
    return [...props.rows].sort((a, b) => {
      if (key === "name") {
        return desc ? b.name.localeCompare(a.name) : a.name.localeCompare(b.name)
      }
      const av = (a[key] ?? -1) as number
      const bv = (b[key] ?? -1) as number
      if (av === bv) return b.calls - a.calls
      return desc ? bv - av : av - bv
    })
  })

  const compactFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { notation: "compact", maximumFractionDigits: 1 }),
  )
  const fullFmt = createMemo(() => new Intl.NumberFormat(language.intl()))
  const usdFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { style: "currency", currency: "USD", maximumFractionDigits: 4 }),
  )

  const compactNum = (v: number) => compactFmt().format(v)
  const fullNum = (v: number) => fullFmt().format(v)
  const fmtUsd = (v: number) => usdFmt().format(v)

  const SortHeader = (h: { col: SortKey; label: string; align?: "left" | "right" }) => (
    <th
      class="cursor-pointer select-none whitespace-nowrap px-2.5 py-2 font-normal hover:text-v2-text-text-strong"
      classList={{ "text-right": h.align === "right" }}
      onClick={() => toggleSort(h.col)}
    >
      <span>{h.label}</span>
      <Show when={sortKey() === h.col}>
        <span class="ml-0.5 text-10-regular">{sortDesc() ? "↓" : "↑"}</span>
      </Show>
    </th>
  )

  return (
    <section
      class="overflow-hidden rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base"
      data-testid={props.testId}
    >
      <Show
        when={sorted().length > 0}
        fallback={<p class="m-0 py-6 text-center text-12-regular text-v2-text-text-muted">{props.emptyText}</p>}
      >
        <div class="overflow-x-auto" data-scrollable>
          <table class="w-full border-collapse text-left text-12-regular tabular-nums">
            <thead class="bg-v2-background-bg-layer-01 text-11-regular text-v2-text-text-muted">
              <tr>
                <SortHeader col="name" label={props.nameHeader} align="left" />
                <SortHeader col="calls" label={language.t("usage.stats.col.calls")} align="right" />
                <SortHeader col="successRate" label={language.t("usage.stats.col.successRate")} align="right" />
                <SortHeader col="totalTokens" label={language.t("usage.stats.col.tokens")} align="right" />
                <SortHeader col="cacheHitRate" label={language.t("usage.stats.col.cacheHitRate")} align="right" />
                <SortHeader col="medianFirstTokenMs" label={language.t("usage.stats.col.firstToken")} align="right" />
                <SortHeader col="avgSpeedTps" label={language.t("usage.stats.col.speed")} align="right" />
                <SortHeader col="costUsd" label={language.t("usage.stats.col.cost")} align="right" />
                <SortHeader col="avgCostPerCall" label={language.t("usage.stats.col.avgCost")} align="right" />
              </tr>
            </thead>
            <tbody class="divide-y divide-v2-border-border-muted">
              <For each={sorted()}>
                {(row) => {
                  const selected = () => props.activeName === row.name
                  return (
                    <tr
                      class="transition-colors hover:bg-v2-overlay-simple-overlay-hover"
                      classList={{
                        "cursor-pointer": Boolean(props.onSelect),
                        "bg-v2-overlay-simple-overlay-hover": selected(),
                      }}
                      onClick={() => props.onSelect?.(selected() ? "" : row.name)}
                    >
                      <td class="max-w-[150px] truncate px-2.5 py-2 font-mono text-12-medium text-v2-text-text-strong sm:max-w-[200px]" title={row.name}>
                        {row.name}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">
                        {fullNum(row.calls)}
                        <Show when={row.failedCalls > 0}>
                          <span class="ml-1 text-11-regular text-v2-state-fg-danger">(-{row.failedCalls})</span>
                        </Show>
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">
                        <span
                          classList={{
                            "text-v2-state-fg-danger": row.successRate < 90,
                            "text-v2-state-fg-warning": row.successRate >= 90 && row.successRate < 98,
                          }}
                        >
                          {row.successRate.toFixed(1)}%
                        </span>
                      </td>
                      <td
                        class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-base"
                        title={`${language.t("usage.logs.col.freshInput")} ${fullNum(row.freshInputTokens)} · ${language.t("usage.logs.col.output")} ${fullNum(row.outputTokens)} · ${language.t("usage.logs.col.cacheRead")} ${fullNum(row.cachedTokens)}`}
                      >
                        {compactNum(row.totalTokens)}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">
                        {row.cacheHitRate > 0 ? `${row.cacheHitRate.toFixed(1)}%` : "—"}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">
                        {formatLatencyMs(row.medianFirstTokenMs)}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-muted">
                        {formatSpeedTps(row.avgSpeedTps)}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right font-medium text-v2-text-text-strong">
                        {fmtUsd(row.costUsd)}
                      </td>
                      <td class="whitespace-nowrap px-2.5 py-2 text-right text-v2-text-text-faint">
                        {fmtUsd(row.avgCostPerCall)}
                      </td>
                    </tr>
                  )
                }}
              </For>
            </tbody>
          </table>
        </div>
      </Show>
    </section>
  )
}
