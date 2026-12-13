import { createMemo, createSignal, For, Show } from "solid-js"
import IconActivity from "~icons/lucide/activity"
import IconArrowDown from "~icons/lucide/arrow-down"
import IconArrowUp from "~icons/lucide/arrow-up"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronUp from "~icons/lucide/chevron-up"
import IconClock from "~icons/lucide/clock"
import IconCpu from "~icons/lucide/cpu"
import IconGauge from "~icons/lucide/gauge"
import IconHardDrive from "~icons/lucide/hard-drive"
import IconListOrdered from "~icons/lucide/list-ordered"
import IconMemoryStick from "~icons/lucide/memory-stick"
import { formatBytes, formatBytesPerSec, formatUptime, percentOf } from "./format"
import { type SSHLabels } from "./labels"
import { type SSHMetrics, type SSHProcess } from "./types"

type MonitorBarProps = {
  hostName?: string
  metrics?: SSHMetrics
  cpuHistory?: number[]
  enabled: boolean
  expanded: boolean
  labels: SSHLabels
  onCopyCommand?: (cmd: string) => void
  onToggleExpanded: () => void
  onToggleEnabled: () => void
}

function metricColor(pct: number): string {
  if (pct >= 85) return "var(--ssh-danger)"
  if (pct >= 65) return "var(--ssh-warning)"
  return "var(--ssh-success)"
}

function latencyColor(ms: number): string {
  if (ms <= 0) return "var(--text-weak)"
  if (ms < 50) return "var(--ssh-success)"
  if (ms < 150) return "var(--ssh-warning)"
  return "var(--ssh-danger)"
}

function procCpuColor(pct: number): string {
  if (pct >= 50) return "var(--ssh-danger)"
  if (pct >= 15) return "var(--ssh-warning)"
  return "var(--text-base)"
}

export function MonitorBar(props: MonitorBarProps) {
  const [sortBy, setSortBy] = createSignal<"cpu" | "mem">("cpu")
  const [showProcesses, setShowProcesses] = createSignal(true)

  const memPct = () => (props.metrics ? percentOf(props.metrics.memUsedBytes, props.metrics.memTotalBytes) : 0)
  const swapPct = () => (props.metrics ? percentOf(props.metrics.swapUsedBytes, props.metrics.swapTotalBytes) : 0)
  const diskPct = () => (props.metrics ? percentOf(props.metrics.diskUsedBytes, props.metrics.diskTotalBytes) : 0)
  const cpuPct = () => (props.metrics ? Math.min(100, Math.max(0, props.metrics.cpuPercent)) : 0)
  const latencyMs = () => Math.round(props.metrics?.latencyMs ?? 0)

  const sortedProcesses = createMemo<SSHProcess[]>(() => {
    const list = [...(props.metrics?.processes ?? [])]
    if (sortBy() === "mem") {
      list.sort((a, b) => b.memPercent - a.memPercent || b.rssBytes - a.rssBytes || b.cpuPercent - a.cpuPercent)
    } else {
      list.sort((a, b) => b.cpuPercent - a.cpuPercent || b.rssBytes - a.rssBytes)
    }
    return list
  })

  return (
    <div class="shrink-0 border-t border-border-weak-base bg-v2-background-bg-base text-[11px] text-v2-text-text-base select-none">
      {/* Compact status strip: RTT latency + CPU + sparkline + Mem + Disk + Net + Load */}
      <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-1">
        <div class="flex min-w-0 flex-wrap items-center gap-3">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 font-medium text-v2-text-text-strong hover:opacity-80"
            onClick={() => props.onToggleExpanded()}
            title={props.expanded ? props.labels.monitorCollapse : props.labels.monitorExpand}
          >
            <IconActivity
              class="size-3.5"
              style={{ color: props.enabled ? "var(--ssh-success)" : "var(--text-weak)" }}
            />
            <span>{props.labels.monitorTitle}</span>
            <Show when={props.expanded} fallback={<IconChevronUp class="size-3 text-v2-text-text-muted" />}>
              <IconChevronDown class="size-3 text-v2-text-text-muted" />
            </Show>
          </button>

          <Show
            when={props.enabled && props.metrics}
            fallback={
              <span class="text-v2-text-text-muted">
                {props.enabled ? props.labels.monitorWaiting : props.hostName || "-"}
              </span>
            }
          >
            {(m) => (
              <div class="flex flex-wrap items-center gap-3 font-mono text-[11px]">
                <span
                  class="inline-flex items-center gap-1 font-medium"
                  style={{ color: latencyColor(latencyMs()) }}
                  title={props.labels.monitorLatency}
                >
                  <IconGauge class="size-3" />
                  <span>{latencyMs() > 0 ? `${latencyMs()}ms` : "-"}</span>
                </span>
                <span class="inline-flex items-center gap-1.5">
                  <IconCpu class="size-3" style={{ color: metricColor(cpuPct()) }} />
                  <span>{cpuPct().toFixed(1)}%</span>
                  <Show when={(props.cpuHistory?.length ?? 0) > 0}>
                    <span class="inline-flex h-3.5 items-end gap-[2px]">
                      <For each={(props.cpuHistory ?? []).slice(-10)}>
                        {(sample) => (
                          <span
                            class="w-[3px] rounded-t"
                            style={{
                              height: `${Math.max(2, Math.round((Math.min(100, sample) / 100) * 14))}px`,
                              "background-color": metricColor(sample),
                            }}
                          />
                        )}
                      </For>
                    </span>
                  </Show>
                </span>
                <span class="inline-flex items-center gap-1">
                  <IconMemoryStick class="size-3" style={{ color: metricColor(memPct()) }} />
                  <span>{memPct().toFixed(0)}%</span>
                </span>
                <span class="inline-flex items-center gap-1">
                  <IconHardDrive class="size-3" style={{ color: metricColor(diskPct()) }} />
                  <span>{diskPct().toFixed(0)}%</span>
                </span>
                <span class="inline-flex items-center gap-1" style={{ color: "var(--ssh-info)" }}>
                  <IconArrowDown class="size-3" />
                  <span>{formatBytesPerSec(m().netRxBytesPerSec)}</span>
                </span>
                <span class="inline-flex items-center gap-1" style={{ color: "var(--ssh-success)" }}>
                  <IconArrowUp class="size-3" />
                  <span>{formatBytesPerSec(m().netTxBytesPerSec)}</span>
                </span>
                <span class="hidden md:inline text-v2-text-text-muted">
                  {props.labels.monitorLoad}: {m().load1.toFixed(2)} {m().load5.toFixed(2)} {m().load15.toFixed(2)}
                </span>
              </div>
            )}
          </Show>
        </div>

        <label class="inline-flex items-center gap-1.5 text-[11px] text-v2-text-text-muted cursor-pointer">
          <input type="checkbox" checked={props.enabled} onChange={() => props.onToggleEnabled()} />
          <span>{props.labels.monitorEnable}</span>
        </label>
      </div>

      {/* Expanded panel: vibrant metric progress bars + FinalShell-style Top Processes list */}
      <Show when={props.expanded && props.enabled && props.metrics}>
        {(m) => (
          <div class="border-t border-border-weak-base bg-v2-background-bg-deep">
            <div class="grid grid-cols-2 gap-3 px-3 py-2.5 sm:grid-cols-4">
              {/* CPU */}
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-v2-text-text-muted">
                    {props.labels.monitorCPU} ({m().cpuCores || 1}c)
                  </span>
                  <span class="font-mono font-semibold" style={{ color: metricColor(cpuPct()) }}>
                    {cpuPct().toFixed(1)}%
                  </span>
                </div>
                <div
                  class="h-2 w-full overflow-hidden rounded-full"
                  style={{ "background-color": "var(--ssh-track)" }}
                >
                  <div
                    class="h-full rounded-full transition-all duration-300"
                    style={{
                      width: `${Math.max(cpuPct() > 0 ? 2 : 0, cpuPct())}%`,
                      "background-color": metricColor(cpuPct()),
                    }}
                  />
                </div>
                <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                  {props.labels.monitorLoad}: {m().load1.toFixed(2)}, {m().load5.toFixed(2)}, {m().load15.toFixed(2)}
                </div>
              </div>

              {/* Memory */}
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-v2-text-text-muted">{props.labels.monitorMemory}</span>
                  <span class="font-mono font-semibold" style={{ color: metricColor(memPct()) }}>
                    {formatBytes(m().memUsedBytes)} / {formatBytes(m().memTotalBytes)}
                  </span>
                </div>
                <div
                  class="h-2 w-full overflow-hidden rounded-full"
                  style={{ "background-color": "var(--ssh-track)" }}
                >
                  <div
                    class="h-full rounded-full transition-all duration-300"
                    style={{
                      width: `${Math.max(memPct() > 0 ? 2 : 0, memPct())}%`,
                      "background-color": metricColor(memPct()),
                    }}
                  />
                </div>
                <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                  {props.labels.monitorSwap}:{" "}
                  {m().swapTotalBytes > 0
                    ? `${formatBytes(m().swapUsedBytes)} / ${formatBytes(m().swapTotalBytes)} (${swapPct().toFixed(0)}%)`
                    : "-"}
                </div>
              </div>

              {/* Disk */}
              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-v2-text-text-muted">
                    {props.labels.monitorDisk} ({m().diskMount || "/"})
                  </span>
                  <span class="font-mono font-semibold" style={{ color: metricColor(diskPct()) }}>
                    {diskPct().toFixed(1)}%
                  </span>
                </div>
                <div
                  class="h-2 w-full overflow-hidden rounded-full"
                  style={{ "background-color": "var(--ssh-track)" }}
                >
                  <div
                    class="h-full rounded-full transition-all duration-300"
                    style={{
                      width: `${Math.max(diskPct() > 0 ? 2 : 0, diskPct())}%`,
                      "background-color": metricColor(diskPct()),
                    }}
                  />
                </div>
                <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                  {formatBytes(m().diskUsedBytes)} / {formatBytes(m().diskTotalBytes)}
                </div>
              </div>

              {/* Network, RTT & Host */}
              <div class="space-y-1">
                <div class="flex items-center justify-between gap-2">
                  <span class="truncate font-medium text-v2-text-text-strong">{m().hostname || props.hostName}</span>
                  <span
                    class="shrink-0 font-mono text-[10px] font-semibold"
                    style={{ color: latencyColor(latencyMs()) }}
                  >
                    {props.labels.monitorLatency} {latencyMs() > 0 ? `${latencyMs()}ms` : "-"}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-2 font-mono text-[11px]">
                  <span class="flex items-center gap-2">
                    <span style={{ color: "var(--ssh-info)" }}>↓ {formatBytesPerSec(m().netRxBytesPerSec)}</span>
                    <span style={{ color: "var(--ssh-success)" }}>↑ {formatBytesPerSec(m().netTxBytesPerSec)}</span>
                  </span>
                  <span class="inline-flex shrink-0 items-center gap-1 text-[10px] text-v2-text-text-muted">
                    <IconClock class="size-3" />
                    {formatUptime(m().uptimeSec)}
                  </span>
                </div>
                <div class="truncate text-[10px] text-v2-text-text-muted">{m().os || "-"}</div>
              </div>
            </div>

            {/* Process list */}
            <div class="border-t border-border-weak-base/70">
              <div class="flex items-center justify-between px-3 py-1">
                <button
                  type="button"
                  class="inline-flex items-center gap-1.5 text-[11px] font-medium text-v2-text-text-muted hover:text-v2-text-text-strong"
                  onClick={() => setShowProcesses((v) => !v)}
                >
                  <IconListOrdered class="size-3" style={{ color: "var(--ssh-info)" }} />
                  <span>
                    {props.labels.monitorProcesses} ({sortedProcesses().length})
                  </span>
                  <Show when={showProcesses()} fallback={<IconChevronUp class="size-3" />}>
                    <IconChevronDown class="size-3" />
                  </Show>
                </button>

                <Show when={showProcesses()}>
                  <div class="inline-flex rounded border border-border-weak-base bg-v2-background-bg-base p-0.5 text-[10px]">
                    <button
                      type="button"
                      class="rounded px-2 py-0.5 transition-colors"
                      classList={{
                        "bg-surface-base-active text-v2-text-text-strong font-medium": sortBy() === "cpu",
                        "text-v2-text-text-muted hover:text-v2-text-text-base": sortBy() !== "cpu",
                      }}
                      onClick={() => setSortBy("cpu")}
                    >
                      {props.labels.monitorSortCPU}
                    </button>
                    <button
                      type="button"
                      class="rounded px-2 py-0.5 transition-colors"
                      classList={{
                        "bg-surface-base-active text-v2-text-text-strong font-medium": sortBy() === "mem",
                        "text-v2-text-text-muted hover:text-v2-text-text-base": sortBy() !== "mem",
                      }}
                      onClick={() => setSortBy("mem")}
                    >
                      {props.labels.monitorSortMem}
                    </button>
                  </div>
                </Show>
              </div>

              <Show when={showProcesses()}>
                <div class="max-h-40 overflow-auto border-t border-border-weak-base/50">
                  <Show
                    when={sortedProcesses().length > 0}
                    fallback={
                      <div class="px-3 py-3 text-center text-[11px] text-v2-text-text-muted">
                        {props.labels.monitorNoProcesses}
                      </div>
                    }
                  >
                    <table class="w-full border-collapse text-left font-mono text-[10px]">
                      <thead class="sticky top-0 bg-v2-background-bg-base text-v2-text-text-muted">
                        <tr>
                          <th class="px-2.5 py-1 font-medium">{props.labels.monitorColPID}</th>
                          <th class="px-2 py-1 font-medium">{props.labels.monitorColUser}</th>
                          <th class="px-2 py-1 text-right font-medium">{props.labels.monitorColCPU}</th>
                          <th class="px-2 py-1 text-right font-medium">{props.labels.monitorColMem}</th>
                          <th class="px-2 py-1 text-right font-medium">{props.labels.monitorColRSS}</th>
                          <th class="px-2.5 py-1 font-medium">{props.labels.monitorColCommand}</th>
                        </tr>
                      </thead>
                      <tbody class="divide-y divide-border-weak-base/40">
                        <For each={sortedProcesses()}>
                          {(proc) => (
                            <tr
                              class="cursor-pointer hover:bg-surface-base-hover/70"
                              title={proc.command}
                              onClick={() => props.onCopyCommand?.(proc.command)}
                            >
                              <td class="whitespace-nowrap px-2.5 py-0.5 text-v2-text-text-muted">{proc.pid}</td>
                              <td class="whitespace-nowrap px-2 py-0.5 text-v2-text-text-muted">{proc.user}</td>
                              <td
                                class="whitespace-nowrap px-2 py-0.5 text-right font-medium"
                                style={{ color: procCpuColor(proc.cpuPercent) }}
                              >
                                {proc.cpuPercent.toFixed(1)}%
                              </td>
                              <td class="whitespace-nowrap px-2 py-0.5 text-right text-v2-text-text-base">
                                {proc.memPercent.toFixed(1)}%
                              </td>
                              <td class="whitespace-nowrap px-2 py-0.5 text-right text-v2-text-text-muted">
                                {formatBytes(proc.rssBytes)}
                              </td>
                              <td class="max-w-[420px] truncate px-2.5 py-0.5 text-v2-text-text-strong">
                                {proc.command}
                              </td>
                            </tr>
                          )}
                        </For>
                      </tbody>
                    </table>
                  </Show>
                </div>
              </Show>
            </div>
          </div>
        )}
      </Show>
    </div>
  )
}
