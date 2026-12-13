import { For, Show } from "solid-js"
import IconActivity from "~icons/lucide/activity"
import IconArrowDown from "~icons/lucide/arrow-down"
import IconArrowUp from "~icons/lucide/arrow-up"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronUp from "~icons/lucide/chevron-up"
import IconClock from "~icons/lucide/clock"
import IconCpu from "~icons/lucide/cpu"
import IconHardDrive from "~icons/lucide/hard-drive"
import IconMemoryStick from "~icons/lucide/memory-stick"
import { formatBytes, formatBytesPerSec, formatUptime, percentOf } from "./format"
import { type SSHLabels } from "./labels"
import { type SSHMetrics } from "./types"

type MonitorBarProps = {
  hostName?: string
  metrics?: SSHMetrics
  cpuHistory?: number[]
  enabled: boolean
  expanded: boolean
  labels: SSHLabels
  onToggleExpanded: () => void
  onToggleEnabled: () => void
}

function barColor(pct: number): string {
  if (pct >= 85) return "bg-rose-500"
  if (pct >= 65) return "bg-amber-400"
  return "bg-emerald-400"
}

export function MonitorBar(props: MonitorBarProps) {
  const memPct = () => (props.metrics ? percentOf(props.metrics.memUsedBytes, props.metrics.memTotalBytes) : 0)
  const swapPct = () => (props.metrics ? percentOf(props.metrics.swapUsedBytes, props.metrics.swapTotalBytes) : 0)
  const diskPct = () => (props.metrics ? percentOf(props.metrics.diskUsedBytes, props.metrics.diskTotalBytes) : 0)
  const cpuPct = () => (props.metrics ? Math.min(100, Math.max(0, props.metrics.cpuPercent)) : 0)

  return (
    <div class="shrink-0 border-t border-border-weak-base bg-v2-background-bg-base text-[11px] text-v2-text-text-base select-none">
      {/* Compact MobaXterm / mobaxtauri status strip with inline CPU sparkline */}
      <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-1">
        <div class="flex min-w-0 flex-wrap items-center gap-3">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 font-medium text-v2-text-text-strong hover:opacity-80"
            onClick={() => props.onToggleExpanded()}
            title={props.expanded ? props.labels.monitorCollapse : props.labels.monitorExpand}
          >
            <IconActivity class={`size-3.5 ${props.enabled ? "text-emerald-400" : "text-v2-text-text-muted"}`} />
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
                <span class="inline-flex items-center gap-1.5">
                  <IconCpu class="size-3 text-v2-text-text-muted" />
                  <span>{cpuPct().toFixed(1)}%</span>
                  <Show when={(props.cpuHistory?.length ?? 0) > 0}>
                    <span class="inline-flex h-3.5 items-end gap-px">
                      <For each={(props.cpuHistory ?? []).slice(-10)}>
                        {(sample) => (
                          <span
                            class={`w-0.5 rounded-t ${barColor(sample)}`}
                            style={{ height: `${Math.max(2, Math.round((Math.min(100, sample) / 100) * 14))}px` }}
                          />
                        )}
                      </For>
                    </span>
                  </Show>
                </span>
                <span class="inline-flex items-center gap-1">
                  <IconMemoryStick class="size-3 text-v2-text-text-muted" />
                  <span>{memPct().toFixed(0)}%</span>
                </span>
                <span class="inline-flex items-center gap-1">
                  <IconHardDrive class="size-3 text-v2-text-text-muted" />
                  <span>{diskPct().toFixed(0)}%</span>
                </span>
                <span class="inline-flex items-center gap-1 text-sky-400">
                  <IconArrowDown class="size-3" />
                  <span>{formatBytesPerSec(m().netRxBytesPerSec)}</span>
                </span>
                <span class="inline-flex items-center gap-1 text-emerald-400">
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

      {/* Expanded metrics panel */}
      <Show when={props.expanded && props.enabled && props.metrics}>
        {(m) => (
          <div class="grid grid-cols-2 gap-2.5 border-t border-border-weak-base bg-v2-background-bg-deep px-3 py-2 sm:grid-cols-4">
            <div class="space-y-1">
              <div class="flex items-center justify-between">
                <span class="text-v2-text-text-muted">
                  {props.labels.monitorCPU} ({m().cpuCores || 1}c)
                </span>
                <span class="font-mono font-medium text-v2-text-text-strong">{cpuPct().toFixed(1)}%</span>
              </div>
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-surface-base-hover">
                <div class={`h-full transition-all duration-300 ${barColor(cpuPct())}`} style={{ width: `${cpuPct()}%` }} />
              </div>
              <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                {props.labels.monitorLoad}: {m().load1.toFixed(2)}, {m().load5.toFixed(2)}, {m().load15.toFixed(2)}
              </div>
            </div>

            <div class="space-y-1">
              <div class="flex items-center justify-between">
                <span class="text-v2-text-text-muted">{props.labels.monitorMemory}</span>
                <span class="font-mono font-medium text-v2-text-text-strong">
                  {formatBytes(m().memUsedBytes)} / {formatBytes(m().memTotalBytes)}
                </span>
              </div>
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-surface-base-hover">
                <div class={`h-full transition-all duration-300 ${barColor(memPct())}`} style={{ width: `${memPct()}%` }} />
              </div>
              <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                {props.labels.monitorSwap}:{" "}
                {m().swapTotalBytes > 0
                  ? `${formatBytes(m().swapUsedBytes)} / ${formatBytes(m().swapTotalBytes)} (${swapPct().toFixed(0)}%)`
                  : "-"}
              </div>
            </div>

            <div class="space-y-1">
              <div class="flex items-center justify-between">
                <span class="text-v2-text-text-muted">
                  {props.labels.monitorDisk} ({m().diskMount || "/"})
                </span>
                <span class="font-mono font-medium text-v2-text-text-strong">{diskPct().toFixed(1)}%</span>
              </div>
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-surface-base-hover">
                <div class={`h-full transition-all duration-300 ${barColor(diskPct())}`} style={{ width: `${diskPct()}%` }} />
              </div>
              <div class="truncate font-mono text-[10px] text-v2-text-text-muted">
                {formatBytes(m().diskUsedBytes)} / {formatBytes(m().diskTotalBytes)}
              </div>
            </div>

            <div class="space-y-1">
              <div class="flex items-center justify-between">
                <span class="truncate font-medium text-v2-text-text-strong">{m().hostname || props.hostName}</span>
                <span class="inline-flex shrink-0 items-center gap-1 font-mono text-[10px] text-v2-text-text-muted">
                  <IconClock class="size-3" />
                  {formatUptime(m().uptimeSec)}
                </span>
              </div>
              <div class="flex items-center gap-3 font-mono text-[11px]">
                <span class="text-sky-400">↓ {formatBytesPerSec(m().netRxBytesPerSec)}</span>
                <span class="text-emerald-400">↑ {formatBytesPerSec(m().netTxBytesPerSec)}</span>
              </div>
              <div class="truncate text-[10px] text-v2-text-text-muted">{m().os || "-"}</div>
            </div>
          </div>
        )}
      </Show>
    </div>
  )
}
