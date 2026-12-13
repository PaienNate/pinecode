import { type Item } from "@opencode/client/promise"
import { useTheme } from "@opencode/ui/theme/context"
import { createEffect, onCleanup, onMount, type Component } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { type ECharts, type EChartsCoreOption, loadECharts } from "@/settings/servers/echarts-loader"

const TIER_COLORS: Record<string, string> = {
  core: "#10b981",
  working: "#6366f1",
  episodic: "#f59e0b",
  shadow: "#94a3b8",
}

function escapeHtml(raw: string): string {
  return raw
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
}

export const MemoryWeightMap: Component<{
  items: readonly Item[]
  onSelect: (item: Item) => void
}> = (props) => {
  const language = useLanguage()
  const theme = useTheme()
  let container: HTMLDivElement | undefined
  let chart: ECharts | undefined
  let resizeObserver: ResizeObserver | undefined

  const buildOption = (): EChartsCoreOption => {
    const dark = theme.mode() === "dark"
    const textColor = dark ? "#e5e7eb" : "#111827"
    const mutedColor = dark ? "#9ca3af" : "#6b7280"
    const gridBorder = dark ? "rgba(255,255,255,0.08)" : "rgba(0,0,0,0.08)"
    const tooltipBg = dark ? "#18181b" : "#ffffff"

    const groups: Record<string, Array<{ value: [number, number, number]; item: Item }>> = {
      core: [],
      working: [],
      episodic: [],
      shadow: [],
    }
    for (const item of props.items) {
      const bucket = groups[item.tier] ?? groups.working
      bucket.push({
        value: [
          Math.round((item.strength ?? 0) * 100),
          Math.round((item.importance ?? 0) * 100),
          Math.round((item.effectiveWeight ?? 0) * 100),
        ],
        item,
      })
    }

    const tierNames: Record<string, string> = {
      core: language.t("settings.memory.tier.core"),
      working: language.t("settings.memory.tier.working"),
      episodic: language.t("settings.memory.tier.episodic"),
      shadow: language.t("settings.memory.tier.shadow"),
    }

    const series = (["core", "working", "episodic", "shadow"] as const).map((tier) => ({
      name: tierNames[tier],
      type: "scatter",
      data: groups[tier].map((entry) => ({
        value: entry.value,
        itemData: entry.item,
        itemStyle: {
          color: TIER_COLORS[tier],
          opacity: tier === "shadow" ? 0.55 : 0.88,
          borderColor: entry.item.pinned ? "#fbbf24" : "transparent",
          borderWidth: entry.item.pinned ? 2.5 : 0,
        },
      })),
      symbolSize: (val: number[]) => {
        const weight = val[2] ?? 20
        return Math.max(12, Math.min(40, 10 + weight * 0.3))
      },
      markLine:
        tier === "core"
          ? {
              silent: true,
              symbol: "none",
              lineStyle: { type: "dashed", color: "#f59e0b", width: 1 },
              label: {
                formatter: language.t("settings.memory.map.shadowLine"),
                color: mutedColor,
                fontSize: 11,
              },
              data: [{ xAxis: 15 }],
            }
          : undefined,
    }))

    return {
      backgroundColor: "transparent",
      legend: {
        top: 6,
        textStyle: { color: textColor, fontSize: 12 },
      },
      grid: { left: 52, right: 24, top: 44, bottom: 42 },
      tooltip: {
        trigger: "item",
        backgroundColor: tooltipBg,
        borderColor: gridBorder,
        textStyle: { color: textColor, fontSize: 12 },
        formatter: (params: unknown) => {
          const rec = params as { data?: { itemData?: Item } }
          const it = rec.data?.itemData
          if (!it) return ""
          const w = Math.round(it.effectiveWeight * 100)
          const imp = Math.round(it.importance * 100)
          const str = Math.round(it.strength * 100)
          const preview = it.content.length > 90 ? `${it.content.slice(0, 90)}…` : it.content
          return [
            `<strong>${escapeHtml(it.title)}</strong>${it.pinned ? " ★" : ""}`,
            `${escapeHtml(tierNames[it.tier] ?? it.tier)} · ${language.t("settings.memory.weight.composite")}: <b>${w}%</b>`,
            `${language.t("settings.memory.weight.importance")}: ${imp}% · ${language.t("settings.memory.weight.strength")}: ${str}% · ${language.t("settings.memory.recalls", { count: it.recallCount })}`,
            `<span style="color:${mutedColor}">${escapeHtml(preview)}</span>`,
          ].join("<br/>")
        },
      },
      xAxis: {
        type: "value",
        min: 0,
        max: 100,
        name: language.t("settings.memory.map.xAxis"),
        nameLocation: "middle",
        nameGap: 24,
        nameTextStyle: { color: mutedColor, fontSize: 11 },
        axisLabel: { color: mutedColor, formatter: "{value}%" },
        splitLine: { lineStyle: { color: gridBorder } },
      },
      yAxis: {
        type: "value",
        min: 0,
        max: 100,
        name: language.t("settings.memory.map.yAxis"),
        nameTextStyle: { color: mutedColor, fontSize: 11 },
        axisLabel: { color: mutedColor, formatter: "{value}%" },
        splitLine: { lineStyle: { color: gridBorder } },
      },
      series,
    }
  }

  onMount(() => {
    let disposed = false
    void loadECharts().then((runtime) => {
      if (disposed || !container) return
      chart = runtime.init(container)
      chart.setOption(buildOption())
      chart.on("click", (params: unknown) => {
        const rec = params as { data?: { itemData?: Item } }
        if (rec.data?.itemData) {
          props.onSelect(rec.data.itemData)
        }
      })
      if (typeof ResizeObserver !== "undefined") {
        resizeObserver = new ResizeObserver(() => chart?.resize())
        resizeObserver.observe(container)
      }
    })
    onCleanup(() => {
      disposed = true
      resizeObserver?.disconnect()
      chart?.dispose()
      chart = undefined
    })
  })

  createEffect(() => {
    // Track items & theme changes reactively.
    void props.items
    void theme.mode()
    if (chart) {
      chart.setOption(buildOption(), true)
    }
  })

  return <div ref={container} class="memory-map-box" />
}
