import { type ServerGoroutines, type ServerMetrics } from "@opencode/client/promise"
import { Button } from "@opencode/ui/button"
import { Badge } from "@opencode/ui/badge"
import { useTheme } from "@opencode/ui/theme/context"
import { keepPreviousData, skipToken, useQuery } from "@tanstack/solid-query"
import { type Component, For, Show, createEffect, createMemo, createSignal, onCleanup, onMount } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { type ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { showToast } from "@/shell/notifications/toast"
import { errorMessage } from "@/shell/layout/helpers"
import { type ECharts, type EChartsCoreOption, type EChartsRuntime, loadECharts } from "./echarts-loader"
import "./dashboard.css"

type RefreshRate = 1000 | 2000 | 5000 | 0

const REFRESH_RATES: readonly { value: RefreshRate; labelKey?: string; raw?: string }[] = [
  { value: 1000, raw: "1s" },
  { value: 2000, raw: "2s" },
  { value: 5000, raw: "5s" },
  { value: 0, labelKey: "settings.server.monitor.pause" },
]

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B"
  const units = ["B", "KB", "MB", "GB", "TB"]
  let value = bytes
  let idx = 0
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024
    idx++
  }
  const digits = value >= 100 ? 0 : value >= 10 ? 1 : 2
  return `${value.toFixed(digits)} ${units[idx]}`
}

function formatMB(bytes: number): number {
  return Number((bytes / (1024 * 1024)).toFixed(1))
}

function formatPercent(value: number): string {
  if (!Number.isFinite(value)) return "0.0%"
  return `${Math.max(0, Math.min(100, value)).toFixed(1)}%`
}

function formatUptime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "0s"
  const total = Math.floor(seconds)
  const days = Math.floor(total / 86400)
  const hours = Math.floor((total % 86400) / 3600)
  const mins = Math.floor((total % 3600) / 60)
  const secs = total % 60
  if (days > 0) return `${days}d ${hours}h ${mins}m`
  if (hours > 0) return `${hours}h ${mins}m`
  if (mins > 0) return `${mins}m ${secs}s`
  return `${secs}s`
}

function formatTimeAxis(tsMs: number): string {
  const date = new Date(tsMs)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}

function gaugeColor(pct: number): string {
  if (pct >= 85) return "#ef4444"
  if (pct >= 65) return "#f59e0b"
  return "#10b981"
}

interface ChartThemePalette {
  text: string
  muted: string
  border: string
  track: string
  tooltipBg: string
  tooltipBorder: string
}

function readPalette(dark: boolean): ChartThemePalette {
  if (typeof window === "undefined") {
    return {
      text: dark ? "#e5e7eb" : "#111827",
      muted: dark ? "#9ca3af" : "#6b7280",
      border: dark ? "rgba(255,255,255,0.08)" : "rgba(0,0,0,0.08)",
      track: dark ? "rgba(255,255,255,0.10)" : "rgba(0,0,0,0.08)",
      tooltipBg: dark ? "#18181b" : "#ffffff",
      tooltipBorder: dark ? "rgba(255,255,255,0.14)" : "rgba(0,0,0,0.12)",
    }
  }
  const styles = getComputedStyle(document.documentElement)
  const pick = (name: string, fallback: string) => styles.getPropertyValue(name).trim() || fallback
  return {
    text: pick("--v2-text-text-base", dark ? "#e5e7eb" : "#111827"),
    muted: pick("--v2-text-text-muted", dark ? "#9ca3af" : "#6b7280"),
    border: dark ? "rgba(255,255,255,0.08)" : "rgba(0,0,0,0.08)",
    track: dark ? "rgba(255,255,255,0.10)" : "rgba(0,0,0,0.08)",
    tooltipBg: pick("--v2-surface-surface-base", dark ? "#18181b" : "#ffffff"),
    tooltipBorder: pick("--v2-border-border-base", dark ? "rgba(255,255,255,0.14)" : "rgba(0,0,0,0.12)"),
  }
}

function buildGaugeOption(value: number, palette: ChartThemePalette): EChartsCoreOption {
  const clamped = Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0))
  const color = gaugeColor(clamped)
  return {
    animationDurationUpdate: 420,
    animationEasingUpdate: "cubicOut",
    series: [
      {
        type: "gauge",
        startAngle: 215,
        endAngle: -35,
        min: 0,
        max: 100,
        radius: "96%",
        center: ["50%", "58%"],
        progress: {
          show: true,
          roundCap: true,
          width: 10,
          itemStyle: { color },
        },
        pointer: { show: false },
        axisLine: {
          roundCap: true,
          lineStyle: {
            width: 10,
            color: [[1, palette.track]],
          },
        },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: { show: false },
        title: { show: false },
        detail: {
          valueAnimation: true,
          offsetCenter: [0, "4%"],
          fontSize: 22,
          fontWeight: 600,
          color: palette.text,
          formatter: (val: number) => `${val.toFixed(1)}%`,
        },
        data: [{ value: Number(clamped.toFixed(1)) }],
      },
    ],
  }
}

function buildHostTrendOption(
  runtime: EChartsRuntime,
  metrics: ServerMetrics,
  palette: ChartThemePalette,
  labels: { hostCpu: string; hostMem: string; procCpu: string },
): EChartsCoreOption {
  const times = metrics.history.map((s) => formatTimeAxis(s.timestamp))
  const hostCpu = metrics.history.map((s) => Number(s.hostCpuPercent.toFixed(1)))
  const hostMem = metrics.history.map((s) => Number(s.hostMemPercent.toFixed(1)))
  const procCpu = metrics.history.map((s) => Number(s.procCpuPercent.toFixed(1)))

  return {
    animationDuration: 300,
    animationDurationUpdate: 280,
    tooltip: {
      trigger: "axis",
      backgroundColor: palette.tooltipBg,
      borderColor: palette.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: palette.text, fontSize: 11 },
      axisPointer: { type: "cross", label: { backgroundColor: "#3f3f46" } },
    },
    legend: {
      top: 0,
      left: 0,
      itemWidth: 10,
      itemHeight: 6,
      textStyle: { color: palette.muted, fontSize: 11 },
      data: [labels.hostCpu, labels.hostMem, labels.procCpu],
    },
    grid: { left: 36, right: 12, top: 30, bottom: 22 },
    xAxis: {
      type: "category",
      boundaryGap: false,
      data: times,
      axisLine: { lineStyle: { color: palette.border } },
      axisTick: { show: false },
      axisLabel: { color: palette.muted, fontSize: 10, hideOverlap: true },
    },
    yAxis: {
      type: "value",
      min: 0,
      max: 100,
      splitNumber: 4,
      axisLabel: { color: palette.muted, fontSize: 10, formatter: "{value}%" },
      splitLine: { lineStyle: { color: palette.border } },
    },
    series: [
      {
        name: labels.hostCpu,
        type: "line",
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 2, color: "#3b82f6" },
        itemStyle: { color: "#3b82f6" },
        areaStyle: {
          color: new runtime.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(59, 130, 246, 0.28)" },
            { offset: 1, color: "rgba(59, 130, 246, 0.01)" },
          ]),
        },
        data: hostCpu,
      },
      {
        name: labels.hostMem,
        type: "line",
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 2, color: "#10b981" },
        itemStyle: { color: "#10b981" },
        areaStyle: {
          color: new runtime.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(16, 185, 129, 0.22)" },
            { offset: 1, color: "rgba(16, 185, 129, 0.01)" },
          ]),
        },
        data: hostMem,
      },
      {
        name: labels.procCpu,
        type: "line",
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 1.5, type: "dashed", color: "#f59e0b" },
        itemStyle: { color: "#f59e0b" },
        data: procCpu,
      },
    ],
  }
}

function buildRuntimeTrendOption(
  runtime: EChartsRuntime,
  metrics: ServerMetrics,
  palette: ChartThemePalette,
  labels: { rss: string; heapAlloc: string; goroutines: string },
): EChartsCoreOption {
  const times = metrics.history.map((s) => formatTimeAxis(s.timestamp))
  const rssMB = metrics.history.map((s) => formatMB(s.procRssBytes))
  const heapMB = metrics.history.map((s) => formatMB(s.heapAlloc))
  const goroutines = metrics.history.map((s) => s.goroutines)

  return {
    animationDuration: 300,
    animationDurationUpdate: 280,
    tooltip: {
      trigger: "axis",
      backgroundColor: palette.tooltipBg,
      borderColor: palette.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: palette.text, fontSize: 11 },
      axisPointer: { type: "cross", label: { backgroundColor: "#3f3f46" } },
    },
    legend: {
      top: 0,
      left: 0,
      itemWidth: 10,
      itemHeight: 6,
      textStyle: { color: palette.muted, fontSize: 11 },
      data: [labels.rss, labels.heapAlloc, labels.goroutines],
    },
    grid: { left: 46, right: 42, top: 30, bottom: 22 },
    xAxis: {
      type: "category",
      boundaryGap: false,
      data: times,
      axisLine: { lineStyle: { color: palette.border } },
      axisTick: { show: false },
      axisLabel: { color: palette.muted, fontSize: 10, hideOverlap: true },
    },
    yAxis: [
      {
        type: "value",
        min: 0,
        splitNumber: 4,
        axisLabel: { color: palette.muted, fontSize: 10, formatter: "{value} MB" },
        splitLine: { lineStyle: { color: palette.border } },
      },
      {
        type: "value",
        min: 0,
        splitNumber: 4,
        axisLabel: { color: palette.muted, fontSize: 10 },
        splitLine: { show: false },
      },
    ],
    series: [
      {
        name: labels.rss,
        type: "line",
        yAxisIndex: 0,
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 2, color: "#8b5cf6" },
        itemStyle: { color: "#8b5cf6" },
        areaStyle: {
          color: new runtime.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: "rgba(139, 92, 246, 0.24)" },
            { offset: 1, color: "rgba(139, 92, 246, 0.01)" },
          ]),
        },
        data: rssMB,
      },
      {
        name: labels.heapAlloc,
        type: "line",
        yAxisIndex: 0,
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 2, color: "#06b6d4" },
        itemStyle: { color: "#06b6d4" },
        data: heapMB,
      },
      {
        name: labels.goroutines,
        type: "line",
        yAxisIndex: 1,
        smooth: 0.35,
        showSymbol: false,
        lineStyle: { width: 2, color: "#ec4899" },
        itemStyle: { color: "#ec4899" },
        data: goroutines,
      },
    ],
  }
}

async function copyTextSafe(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to legacy textarea copy for non-secure HTTP origins.
    }
  }
  if (typeof document === "undefined") return false
  const area = document.createElement("textarea")
  area.value = text
  area.style.position = "fixed"
  area.style.opacity = "0"
  document.body.appendChild(area)
  area.select()
  try {
    return document.execCommand("copy")
  } finally {
    document.body.removeChild(area)
  }
}

export const ServerSystemDashboard: Component<{ server: ServerConnection.Any }> = (props) => {
  const language = useLanguage()
  const theme = useTheme()
  const serverCtx = useServerCtx(() => props.server)

  const [refreshRate, setRefreshRate] = createSignal<RefreshRate>(2000)
  const [visible, setVisible] = createSignal(typeof document === "undefined" ? true : !document.hidden)
  const [gcBusy, setGcBusy] = createSignal(false)
  const [goroutineBusy, setGoroutineBusy] = createSignal(false)
  const [goroutineDump, setGoroutineDump] = createSignal<ServerGoroutines | undefined>(undefined)
  const [echartsRuntime, setEchartsRuntime] = createSignal<EChartsRuntime | undefined>(undefined)

  const metricsQuery = useQuery(() => {
    const ctx = serverCtx()
    const rate = refreshRate()
    const tabVisible = visible()
    return {
      queryKey: ctx ? ctx.sdk.api.server.metrics.queryKey() : (["server.metrics", "disconnected"] as const),
      queryFn: ctx ? ctx.sdk.api.server.metrics.queryOptions().queryFn : skipToken,
      placeholderData: keepPreviousData,
      retry: false,
      refetchOnMount: "always" as const,
      refetchInterval: rate > 0 && tabVisible ? rate : (false as const),
    }
  })
  // Guard `.data` on `isPending` so initial mount never enters outer <Suspense> and flashes the settings screen.
  const metrics = () => (metricsQuery.isPending ? undefined : metricsQuery.data)
  const loadError = () =>
    metricsQuery.error ? errorMessage(metricsQuery.error, language.t("common.requestFailed")) : undefined
  const fetchMetrics = () => metricsQuery.refetch()

  let cpuGaugeEl: HTMLDivElement | undefined
  let memGaugeEl: HTMLDivElement | undefined
  let diskGaugeEl: HTMLDivElement | undefined
  let hostLineEl: HTMLDivElement | undefined
  let runtimeLineEl: HTMLDivElement | undefined

  let cpuGauge: ECharts | undefined
  let memGauge: ECharts | undefined
  let diskGauge: ECharts | undefined
  let hostLine: ECharts | undefined
  let runtimeLine: ECharts | undefined

  let disposed = false
  let resizeObserver: ResizeObserver | undefined
  const observedEls = new WeakSet<Element>()

  const observeEl = (el: HTMLDivElement | undefined) => {
    if (!el || !resizeObserver || observedEls.has(el)) return
    observedEls.add(el)
    resizeObserver.observe(el)
  }

  onMount(() => {
    void loadECharts().then((rt) => {
      if (!disposed) setEchartsRuntime(rt)
    })

    const onVisibilityChange = () => {
      const isVisible = !document.hidden
      setVisible(isVisible)
      if (isVisible && refreshRate() > 0) {
        void fetchMetrics()
      }
    }
    document.addEventListener("visibilitychange", onVisibilityChange)

    resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(() => {
            cpuGauge?.resize()
            memGauge?.resize()
            diskGauge?.resize()
            hostLine?.resize()
            runtimeLine?.resize()
          })
        : undefined

    onCleanup(() => {
      disposed = true
      document.removeEventListener("visibilitychange", onVisibilityChange)
      resizeObserver?.disconnect()
      cpuGauge?.dispose()
      memGauge?.dispose()
      diskGauge?.dispose()
      hostLine?.dispose()
      runtimeLine?.dispose()
    })
  })

  // Render / incrementally update ECharts whenever metrics, theme mode, locale, or lazy module updates.
  createEffect(() => {
    const rt = echartsRuntime()
    const snap = metrics()
    const isDark = theme.mode() === "dark"
    const hostCpuLabel = language.t("settings.server.monitor.series.hostCpu")
    const hostMemLabel = language.t("settings.server.monitor.series.hostMem")
    const procCpuLabel = language.t("settings.server.monitor.series.procCpu")
    const rssLabel = language.t("settings.server.monitor.series.rss")
    const heapAllocLabel = language.t("settings.server.monitor.series.heapAlloc")
    const goroutinesLabel = language.t("settings.server.monitor.series.goroutines")

    if (!rt || !snap) return

    const ensure = (el: HTMLDivElement | undefined, existing: ECharts | undefined) => {
      if (!el) return undefined
      observeEl(el)
      if (existing && !existing.isDisposed()) return existing
      return rt.init(el, undefined, { renderer: "canvas" })
    }

    cpuGauge = ensure(cpuGaugeEl, cpuGauge)
    memGauge = ensure(memGaugeEl, memGauge)
    diskGauge = ensure(diskGaugeEl, diskGauge)
    hostLine = ensure(hostLineEl, hostLine)
    runtimeLine = ensure(runtimeLineEl, runtimeLine)

    const palette = readPalette(isDark)
    cpuGauge?.setOption(buildGaugeOption(snap.host.cpuPercent, palette))
    memGauge?.setOption(buildGaugeOption(snap.host.memPercent, palette))
    diskGauge?.setOption(buildGaugeOption(snap.host.diskPercent, palette))
    hostLine?.setOption(
      buildHostTrendOption(rt, snap, palette, {
        hostCpu: hostCpuLabel,
        hostMem: hostMemLabel,
        procCpu: procCpuLabel,
      }),
    )
    runtimeLine?.setOption(
      buildRuntimeTrendOption(rt, snap, palette, {
        rss: rssLabel,
        heapAlloc: heapAllocLabel,
        goroutines: goroutinesLabel,
      }),
    )
  })

  const handleTriggerGC = async () => {
    const ctx = serverCtx()
    if (!ctx || gcBusy()) return
    setGcBusy(true)
    try {
      const res = await ctx.sdk.api.server.gc()
      showToast({
        variant: "success",
        title: language.t("settings.server.monitor.gcDone"),
        description: language.t("settings.server.monitor.gcSummary", {
          before: formatBytes(res.heapBefore),
          after: formatBytes(res.heapAfter),
          ms: res.durationMs.toFixed(1),
        }),
      })
      await fetchMetrics()
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, language.t("common.requestFailed")),
      })
    } finally {
      setGcBusy(false)
    }
  }

  const handleCaptureGoroutines = async () => {
    const ctx = serverCtx()
    if (!ctx || goroutineBusy()) return
    setGoroutineBusy(true)
    try {
      const dump = await ctx.sdk.api.server.goroutines()
      setGoroutineDump(dump)
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, language.t("common.requestFailed")),
      })
    } finally {
      setGoroutineBusy(false)
    }
  }

  const handleCopyGoroutines = async () => {
    const dump = goroutineDump()
    if (!dump) return
    const ok = await copyTextSafe(dump.dump)
    if (ok) {
      showToast({
        variant: "success",
        title: language.t("settings.server.monitor.goroutinesCopied"),
      })
    }
  }

  const handleDownloadGoroutines = () => {
    const dump = goroutineDump()
    if (!dump || typeof document === "undefined") return
    const blob = new Blob([dump.dump], { type: "text/plain;charset=utf-8" })
    const url = URL.createObjectURL(blob)
    const link = document.createElement("a")
    link.href = url
    link.download = `pinecode-goroutines-${new Date(dump.capturedAt).toISOString().replaceAll(":", "-")}.txt`
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  }

  const hostHeadline = createMemo(() => {
    const snap = metrics()
    if (!snap) return ""
    const parts = [snap.host.hostname, snap.host.platform || snap.host.os, snap.host.arch].filter(Boolean)
    return parts.join(" · ")
  })

  const paused = createMemo(() => refreshRate() === 0 || !visible())

  return (
    <div class="server-dashboard" data-component="server-system-dashboard">
      <div class="server-dashboard-toolbar">
        <div class="server-dashboard-host-meta">
          <span class="server-dashboard-live-dot" data-paused={paused() ? "true" : "false"} />
          <Show
            when={metrics()}
            fallback={
              <span class="text-12-regular text-v2-text-text-muted">
                {loadError() ?? language.t("settings.server.monitor.loading")}
              </span>
            }
          >
            {(snap) => (
              <>
                <span class="text-12-medium text-v2-text-text-base">{hostHeadline()}</span>
                <Badge variant="subtle">{snap().process.goVersion}</Badge>
                <Badge variant="subtle">PID {snap().process.pid}</Badge>
                <span class="text-11-regular text-v2-text-text-muted">
                  {language.t("settings.server.monitor.uptime", {
                    value: formatUptime(snap().process.uptimeSec),
                  })}
                </span>
              </>
            )}
          </Show>
        </div>

        <div class="server-dashboard-controls">
          <div class="server-dashboard-rate-group" role="group" aria-label={language.t("settings.server.monitor.refreshRate")}>
            <For each={REFRESH_RATES}>
              {(item) => (
                <button
                  type="button"
                  class="server-dashboard-rate-btn"
                  data-active={refreshRate() === item.value ? "true" : "false"}
                  onClick={() => {
                    setRefreshRate(item.value)
                    if (item.value > 0) void fetchMetrics()
                  }}
                >
                  {item.labelKey ? language.t(item.labelKey) : item.raw}
                </button>
              )}
            </For>
          </div>
          <Button size="small" variant="neutral" disabled={gcBusy()} onClick={() => void handleTriggerGC()}>
            {language.t("settings.server.monitor.triggerGC")}
          </Button>
          <Button
            size="small"
            variant="neutral"
            disabled={goroutineBusy()}
            onClick={() => void handleCaptureGoroutines()}
          >
            {language.t("settings.server.monitor.goroutinesDump")}
          </Button>
        </div>
      </div>

      <Show when={metrics()}>
        {(snap) => (
          <>
            <div class="server-dashboard-gauges">
              <div class="server-dashboard-card">
                <div class="server-dashboard-card-head">
                  <span class="server-dashboard-card-title">{language.t("settings.server.monitor.cpu")}</span>
                  <span class="server-dashboard-card-sub">
                    {snap().host.cpuCores}C / {snap().host.cpuThreads}T
                  </span>
                </div>
                <div class="server-dashboard-gauge-canvas" ref={(el) => (cpuGaugeEl = el)} />
                <div class="server-dashboard-gauge-foot">
                  <span>
                    {language.t("settings.server.monitor.processCpu")}:{" "}
                    <strong>{formatPercent(snap().process.cpuPercent)}</strong>
                  </span>
                  <Show
                    when={snap().host.load1 > 0 || snap().host.load5 > 0 || snap().host.load15 > 0}
                    fallback={<span title={snap().host.cpuModel}>{snap().host.cpuModel || snap().host.arch}</span>}
                  >
                    <span>
                      Load: <strong>{snap().host.load1.toFixed(2)}</strong> / {snap().host.load5.toFixed(2)} /{" "}
                      {snap().host.load15.toFixed(2)}
                    </span>
                  </Show>
                </div>
              </div>

              <div class="server-dashboard-card">
                <div class="server-dashboard-card-head">
                  <span class="server-dashboard-card-title">{language.t("settings.server.monitor.memory")}</span>
                  <span class="server-dashboard-card-sub">
                    {formatBytes(snap().host.memUsed)} / {formatBytes(snap().host.memTotal)}
                  </span>
                </div>
                <div class="server-dashboard-gauge-canvas" ref={(el) => (memGaugeEl = el)} />
                <div class="server-dashboard-gauge-foot">
                  <span>
                    {language.t("settings.server.monitor.available")}:{" "}
                    <strong>{formatBytes(snap().host.memAvailable)}</strong>
                  </span>
                  <span>
                    Swap:{" "}
                    <strong>
                      {snap().host.swapTotal > 0
                        ? `${formatBytes(snap().host.swapUsed)} / ${formatBytes(snap().host.swapTotal)}`
                        : "—"}
                    </strong>
                  </span>
                </div>
              </div>

              <div class="server-dashboard-card">
                <div class="server-dashboard-card-head">
                  <span class="server-dashboard-card-title">{language.t("settings.server.monitor.disk")}</span>
                  <span class="server-dashboard-card-sub">
                    {formatBytes(snap().host.diskUsed)} / {formatBytes(snap().host.diskTotal)}
                  </span>
                </div>
                <div class="server-dashboard-gauge-canvas" ref={(el) => (diskGaugeEl = el)} />
                <div class="server-dashboard-gauge-foot">
                  <span>
                    {language.t("settings.server.monitor.diskFree")}:{" "}
                    <strong>{formatBytes(snap().host.diskFree)}</strong>
                  </span>
                  <span title={snap().host.diskPath}>{snap().host.diskPath}</span>
                </div>
              </div>
            </div>

            <div class="server-dashboard-charts">
              <div class="server-dashboard-card">
                <div class="server-dashboard-card-head">
                  <span class="server-dashboard-card-title">{language.t("settings.server.monitor.hostTrend")}</span>
                  <span class="server-dashboard-card-sub">
                    {language.t("settings.server.monitor.samples", { count: snap().history.length })}
                  </span>
                </div>
                <div class="server-dashboard-line-canvas" ref={(el) => (hostLineEl = el)} />
              </div>

              <div class="server-dashboard-card">
                <div class="server-dashboard-card-head">
                  <span class="server-dashboard-card-title">{language.t("settings.server.monitor.runtimeTrend")}</span>
                  <span class="server-dashboard-card-sub">
                    GC #{snap().process.numGC} · {(snap().process.lastGCPauseNs / 1e6).toFixed(2)} ms
                  </span>
                </div>
                <div class="server-dashboard-line-canvas" ref={(el) => (runtimeLineEl = el)} />
              </div>
            </div>

            <div class="server-dashboard-stats-grid">
              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.processMem")}</span>
                <span class="server-dashboard-stat-value">{formatBytes(snap().process.rssBytes)}</span>
                <span class="server-dashboard-stat-hint">
                  Heap {formatBytes(snap().process.heapAlloc)} / Inuse {formatBytes(snap().process.heapInuse)}
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.goroutines")}</span>
                <span class="server-dashboard-stat-value">{snap().process.goroutines}</span>
                <span class="server-dashboard-stat-hint">
                  GC {snap().process.numGC} · Next {formatBytes(snap().process.nextGC)}
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">
                  {language.t("settings.server.monitor.stat.sessionsSse")}
                </span>
                <span class="server-dashboard-stat-value">
                  {snap().runtime.activeSessions} / {snap().runtime.sseClients}
                </span>
                <span class="server-dashboard-stat-hint">
                  {language.t("settings.server.monitor.stat.shellsWorkers", {
                    shells: snap().runtime.runningShells,
                    workers: snap().runtime.workers,
                  })}
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.mcpLsp")}</span>
                <span class="server-dashboard-stat-value">
                  {snap().runtime.mcpConnected}/{snap().runtime.mcpTotal} · {snap().runtime.lspRunning}/
                  {snap().runtime.lspTotal}
                </span>
                <span class="server-dashboard-stat-hint">MCP · LSP</span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.dbSize")}</span>
                <span class="server-dashboard-stat-value">{formatBytes(snap().storage.dbBytes)}</span>
                <span class="server-dashboard-stat-hint" title={snap().storage.dbPath}>
                  <Show
                    when={snap().sqlite}
                    fallback={snap().storage.dbPath}
                  >
                    {(sq) => (
                      <>
                        WAL {formatBytes(sq().walBytes)} · Lock {sq().writeLockMs.toFixed(1)} ms · Free{" "}
                        {sq().freelistPages}p{sq().poolWaitCount > 0 ? ` · Waits ${sq().poolWaitCount}` : ""}
                      </>
                    )}
                  </Show>
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.logSize")}</span>
                <span class="server-dashboard-stat-value">{formatBytes(snap().storage.logBytes)}</span>
                <span class="server-dashboard-stat-hint" title={snap().storage.logDir}>
                  {snap().storage.logDir}
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.hostUptime")}</span>
                <span class="server-dashboard-stat-value">{formatUptime(snap().host.uptimeSec)}</span>
                <span class="server-dashboard-stat-hint">
                  {language.t("settings.server.monitor.stat.serviceUptime", {
                    value: formatUptime(snap().process.uptimeSec),
                  })}
                </span>
              </div>

              <div class="server-dashboard-stat">
                <span class="server-dashboard-stat-label">{language.t("settings.server.monitor.stat.goSys")}</span>
                <span class="server-dashboard-stat-value">{formatBytes(snap().process.sysBytes)}</span>
                <span class="server-dashboard-stat-hint">Stack {formatBytes(snap().process.stackInuse)}</span>
              </div>
            </div>
          </>
        )}
      </Show>

      <Show when={goroutineDump()}>
        {(dump) => (
          <div class="server-dashboard-goroutines">
            <div class="server-dashboard-card-head">
              <div class="flex flex-wrap items-center gap-2">
                <span class="server-dashboard-card-title">
                  {language.t("settings.server.monitor.goroutinesTitle", { count: dump().count })}
                </span>
                <span class="server-dashboard-card-sub">{formatTimeAxis(dump().capturedAt)}</span>
              </div>
              <div class="flex items-center gap-1.5">
                <Button size="small" variant="neutral" onClick={() => void handleCopyGoroutines()}>
                  {language.t("common.copy")}
                </Button>
                <Button size="small" variant="neutral" onClick={handleDownloadGoroutines}>
                  {language.t("settings.server.monitor.download")}
                </Button>
                <Button size="small" variant="neutral" onClick={() => setGoroutineDump(undefined)}>
                  {language.t("common.close")}
                </Button>
              </div>
            </div>
            <pre class="server-dashboard-goroutines-pre">{dump().dump}</pre>
          </div>
        )}
      </Show>
    </div>
  )
}
