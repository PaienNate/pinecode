import { Show, createSignal } from "solid-js"
import { Button } from "@opencode/ui/button"
import { useLanguage } from "@/runtime/i18n/language"

export interface SearchStatusData {
  enabled: boolean
  state: string
  lastError?: string
  progress: {
    processedRows: number
    totalRows: number
    percent: number
    docsPerSecond: number
    targetRowID: number
  }
  index: {
    indexedDocs: number
    userDocs: number
    assistantDocs: number
    sessionTitleDocs: number
    indexedSessions: number
    skippedDocs: number
    totalDBMessages: number
    totalDBSessions: number
    lastIndexedRowID: number
    maxDBRowID: number
    diskBytes: number
    indexFiles: number
    indexExists: boolean
    lastBuildMs: number
    lastSyncAt: number
    lastSyncMs: number
    syncBatches: number
  }
  query: {
    totalQueries: number
    hitQueries: number
    zeroHitQueries: number
    hitRate: number
    avgLatencyMs: number
    p95LatencyMs: number
    lastLatencyMs: number
  }
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B"
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

export function formatDurationMs(ms: number): string {
  if (!ms || ms <= 0) return "0 ms"
  if (ms < 1000) return `${ms} ms`
  return `${(ms / 1000).toFixed(2)} s`
}

export function formatTimestamp(ms: number): string {
  if (!ms || ms <= 0) return "—"
  try {
    return new Date(ms).toLocaleString()
  } catch {
    return "—"
  }
}

export function SearchStatsPanel(props: {
  status: SearchStatusData
  busy: boolean
  onRefresh: () => void
  onDisable: () => void
  onRebuild: () => void
  onClear: () => void
}) {
  const language = useLanguage()
  const t = language.t
  const [confirmClear, setConfirmClear] = createSignal(false)

  return (
    <div
      class="max-h-[45dvh] shrink-0 overflow-y-auto border-b border-border-weak-base bg-surface-raised-base/40 px-3 py-2.5 text-xs sm:px-4 sm:py-3 md:max-h-none md:overflow-visible"
      data-scrollable
    >
      <div class="grid grid-cols-1 gap-2.5 sm:gap-3 md:grid-cols-3">
        {/* Column 1: Index Coverage & Progress */}
        <div class="min-w-0 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-3">
          <div class="mb-2 font-medium text-v2-text-text-strong">{t("search.stats.sectionIndex")}</div>
          <dl class="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 text-v2-text-text-muted">
            <dt class="min-w-0">{t("search.stats.indexedDocs")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">
              {props.status.index.indexedDocs.toLocaleString()} / {props.status.index.totalDBMessages.toLocaleString()}
            </dd>
            <dt>{t("search.stats.userAssistant")}</dt>
            <dd class="font-mono text-v2-text-text-strong">
              {props.status.index.userDocs.toLocaleString()} / {props.status.index.assistantDocs.toLocaleString()}
            </dd>
            <dt>{t("search.stats.titleDocs")}</dt>
            <dd class="font-mono text-v2-text-text-strong">{props.status.index.sessionTitleDocs.toLocaleString()}</dd>
            <dt>{t("search.stats.sessions")}</dt>
            <dd class="font-mono text-v2-text-text-strong">
              {props.status.index.indexedSessions.toLocaleString()} / {props.status.index.totalDBSessions.toLocaleString()}
            </dd>
            <dt>{t("search.stats.skippedDocs")}</dt>
            <dd class="font-mono">{props.status.index.skippedDocs.toLocaleString()}</dd>
            <dt>{t("search.stats.watermark")}</dt>
            <dd class="font-mono">
              {props.status.index.lastIndexedRowID} / {props.status.index.maxDBRowID}
            </dd>
          </dl>
        </div>

        {/* Column 2: Storage & Sync */}
        <div class="min-w-0 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-3">
          <div class="mb-2 font-medium text-v2-text-text-strong">{t("search.stats.sectionDisk")}</div>
          <dl class="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 text-v2-text-text-muted">
            <dt class="min-w-0">{t("search.stats.diskUsage")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">{formatBytes(props.status.index.diskBytes)}</dd>
            <dt class="min-w-0">{t("search.stats.indexFiles")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">{props.status.index.indexFiles.toLocaleString()}</dd>
            <dt class="min-w-0">{t("search.stats.lastBuild")}</dt>
            <dd class="text-right font-mono">{formatDurationMs(props.status.index.lastBuildMs)}</dd>
            <dt class="min-w-0">{t("search.stats.syncBatches")}</dt>
            <dd class="text-right font-mono">{props.status.index.syncBatches.toLocaleString()}</dd>
            <dt class="min-w-0">{t("search.stats.lastSync")}</dt>
            <dd class="text-right font-mono text-[11px]">{formatTimestamp(props.status.index.lastSyncAt)}</dd>
          </dl>
        </div>

        {/* Column 3: Search Hits & Latency */}
        <div class="min-w-0 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-3">
          <div class="mb-2 font-medium text-v2-text-text-strong">{t("search.stats.sectionQuery")}</div>
          <dl class="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 text-v2-text-text-muted">
            <dt class="min-w-0">{t("search.stats.totalQueries")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">{props.status.query.totalQueries.toLocaleString()}</dd>
            <dt class="min-w-0">{t("search.stats.hitMiss")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">
              {props.status.query.hitQueries.toLocaleString()} / {props.status.query.zeroHitQueries.toLocaleString()}
            </dd>
            <dt class="min-w-0">{t("search.stats.hitRate")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">{props.status.query.hitRate.toFixed(1)}%</dd>
            <dt class="min-w-0">{t("search.stats.latency")}</dt>
            <dd class="text-right font-mono text-v2-text-text-strong">
              {props.status.query.avgLatencyMs.toFixed(1)} / {props.status.query.p95LatencyMs.toFixed(1)} /{" "}
              {props.status.query.lastLatencyMs.toFixed(1)} ms
            </dd>
          </dl>
        </div>
      </div>

      {/* Controls */}
      <div class="mt-3 flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <Button size="small" variant="outline" disabled={props.busy} onClick={props.onRefresh}>
            {t("search.status.refresh")}
          </Button>
          <Button size="small" variant="outline" disabled={props.busy} onClick={props.onRebuild}>
            {t("search.actions.rebuild")}
          </Button>
          <Button size="small" variant="outline" disabled={props.busy} onClick={props.onDisable}>
            {t("search.actions.disable")}
          </Button>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <Show
            when={confirmClear()}
            fallback={
              <Button size="small" variant="ghost-danger" disabled={props.busy} onClick={() => setConfirmClear(true)}>
                {t("search.actions.clear")}
              </Button>
            }
          >
            <span class="text-text-critical-base">{t("search.actions.confirmClear")}</span>
            <Button
              size="small"
              variant="danger"
              disabled={props.busy}
              onClick={() => {
                setConfirmClear(false)
                props.onClear()
              }}
            >
              {t("search.actions.confirmYes")}
            </Button>
            <Button size="small" variant="ghost-muted" onClick={() => setConfirmClear(false)}>
              {t("search.actions.cancel")}
            </Button>
          </Show>
        </div>
      </div>
    </div>
  )
}
