import { createEffect, createMemo, createSignal, For, onCleanup, onMount, Show } from "solid-js"
import { useQuery } from "@tanstack/solid-query"
import { Title } from "@solidjs/meta"
import { useNavigate } from "@solidjs/router"
import { Button } from "@opencode/ui/button"
import { Icon } from "@opencode/ui/icon"
import IconClock from "~icons/lucide/clock"
import IconDatabase from "~icons/lucide/database"
import IconMessageSquare from "~icons/lucide/message-square"
import IconMessagesSquare from "~icons/lucide/messages-square"
import IconX from "~icons/lucide/x"
import { useLanguage } from "@/runtime/i18n/language"
import { createApiForServer } from "@/runtime/server/api"
import { ServerConnection, useServers } from "@/runtime/server/registry"
import { sessionHref } from "@/shell/routes/session"
import { formatBytes, formatTimestamp, SearchStatsPanel, type SearchStatusData } from "./stats-panel"

interface HighlightSegment {
  text: string
  match: boolean
}

interface MessageMatch {
  messageID: string
  turnMessageID: string
  sessionID: string
  sessionTitle: string
  projectID: string
  projectName: string
  directory: string
  role: string
  created: number
  score: number
  snippet: HighlightSegment[]
}

interface SessionGroup {
  sessionID: string
  sessionTitle: string
  titleHighlights: HighlightSegment[]
  titleMatched: boolean
  projectID: string
  projectName: string
  directory: string
  updatedAt: number
  score: number
  hitCount: number
  matches: MessageMatch[]
}

interface SearchMessagesPayload {
  query: string
  enabled: boolean
  state: string
  partial: boolean
  progressPercent: number
  tookMs: number
  totalHits: number
  totalSessions: number
  groupBy: string
  sort: string
  sessions: SessionGroup[]
  messages: MessageMatch[]
}

interface ProjectOption {
  id: string
  name?: string
  canonical?: string
}

type RoleFilter = "all" | "user" | "assistant"
type SortMode = "relevance" | "newest"
type ViewMode = "session" | "message"
type TimeRange = "all" | "7d" | "30d" | "90d"

const RECENT_QUERIES_KEY = "pinecode.search.recentQueries.v1"
const MAX_RECENT_QUERIES = 8

const errorMessage = (error: unknown) => (error instanceof Error ? error.message : String(error))

function loadRecentQueries(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_QUERIES_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed)) return []
    return parsed.filter((item): item is string => typeof item === "string" && item.trim().length > 0).slice(0, MAX_RECENT_QUERIES)
  } catch {
    return []
  }
}

function saveRecentQueries(list: readonly string[]) {
  try {
    localStorage.setItem(RECENT_QUERIES_KEY, JSON.stringify(list.slice(0, MAX_RECENT_QUERIES)))
  } catch {
    // Ignore storage quota errors
  }
}

function dirBasename(path?: string): string {
  if (!path) return ""
  const trimmed = path.length > 1 ? path.replace(/\/+$/, "") : path
  return trimmed.split("/").at(-1) || trimmed
}

function HighlightedText(props: { segments: HighlightSegment[]; fallback?: string }) {
  return (
    <Show when={props.segments.length > 0} fallback={<span>{props.fallback ?? ""}</span>}>
      <span>
        <For each={props.segments}>
          {(seg) => (
            <Show when={seg.match} fallback={<span>{seg.text}</span>}>
              <mark
                class="rounded px-0.5 font-medium"
                style={{
                  "background-color": "rgba(245, 158, 11, 0.28)",
                  color: "var(--v2-text-text-base)",
                }}
              >
                {seg.text}
              </mark>
            </Show>
          )}
        </For>
      </span>
    </Show>
  )
}

export default function SearchRoute() {
  const language = useLanguage()
  const servers = useServers()
  const [serverKey, setServerKey] = createSignal("")
  const selected = createMemo(
    () => servers.list.find((conn) => ServerConnection.key(conn) === serverKey()) ?? servers.list[0],
  )

  return (
    <section class="mx-[var(--shell-inline-inset,8px)] mb-[var(--shell-bottom-inset,8px)] mt-[var(--shell-top-inset,8px)] flex min-h-0 w-[calc(100%-2*var(--shell-inline-inset,8px))] min-w-0 flex-1 flex-col overflow-hidden rounded-[10px] bg-v2-background-bg-base shadow-[var(--v2-elevation-raised)]">
      <Title>{`${language.t("search.title")} · PineCode`}</Title>
      <Show when={selected()} keyed>
        {(conn) => (
          <Show when={ServerConnection.http(conn)} keyed>
            {(server) => (
              <SearchWorkspace
                server={server}
                serverKey={ServerConnection.key(conn)}
                servers={servers.list}
                serverLabel={(c) => servers.label(c) || ServerConnection.key(c)}
                onSelectServer={setServerKey}
              />
            )}
          </Show>
        )}
      </Show>
    </section>
  )
}

function SearchWorkspace(props: {
  server: ServerConnection.HttpBase
  serverKey: ServerConnection.Key
  servers: readonly ServerConnection.Any[]
  serverLabel: (conn: ServerConnection.Any) => string
  onSelectServer: (key: string) => void
}) {
  const language = useLanguage()
  const t = language.t
  const navigate = useNavigate()
  const api = createApiForServer({ server: props.server })

  const [status, setStatus] = createSignal<SearchStatusData | undefined>(undefined)
  const [projects, setProjects] = createSignal<ProjectOption[]>([])
  const [results, setResults] = createSignal<SearchMessagesPayload | undefined>(undefined)
  const [searching, setSearching] = createSignal(false)

  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal("")
  const [statsOpen, setStatsOpen] = createSignal(false)

  const [inputQuery, setInputQuery] = createSignal("")
  const [activeQuery, setActiveQuery] = createSignal("")
  const [recentQueries, setRecentQueries] = createSignal<string[]>(loadRecentQueries())
  const [role, setRole] = createSignal<RoleFilter>("all")
  const [projectID, setProjectID] = createSignal("")
  const [timeRange, setTimeRange] = createSignal<TimeRange>("all")
  const [sort, setSort] = createSignal<SortMode>("relevance")
  const [groupBy, setGroupBy] = createSignal<ViewMode>("session")
  const [expandedSessions, setExpandedSessions] = createSignal<Record<string, boolean>>({})

  let disposed = false
  let statusInFlight = false
  onCleanup(() => {
    disposed = true
  })

  // Recent sessions shown by default before the user enters a search query
  const recentSessionsQuery = useQuery(() => ({
    ...api.session.list.queryOptions({ parentID: null, archived: false, order: "desc", limit: 24 }),
    staleTime: 15_000,
    retry: false,
  }))

  const projectNameById = createMemo(() => {
    const map = new Map<string, string>()
    for (const p of projects()) {
      map.set(p.id, p.name || p.canonical || p.id)
    }
    return map
  })

  const fromTimestamp = createMemo(() => {
    const range = timeRange()
    if (range === "all") return ""
    const days = range === "7d" ? 7 : range === "30d" ? 30 : 90
    return String(Date.now() - days * 86_400_000)
  })

  const filteredRecentSessions = createMemo(() => {
    const list = recentSessionsQuery.isPending ? [] : (recentSessionsQuery.data?.data ?? [])
    const pid = projectID()
    const rawFrom = fromTimestamp()
    const from = rawFrom ? Number(rawFrom) : 0
    return list.filter((item) => {
      if (pid && item.projectID !== pid) return false
      if (from > 0 && (item.time?.updated ?? item.time?.created ?? 0) < from) return false
      return true
    })
  })

  const recordRecentQuery = (q: string) => {
    const clean = q.trim()
    if (!clean) return
    setRecentQueries((prev) => {
      const next = [clean, ...prev.filter((item) => item !== clean)].slice(0, MAX_RECENT_QUERIES)
      saveRecentQueries(next)
      return next
    })
  }

  const clearRecentQueries = () => {
    setRecentQueries([])
    saveRecentQueries([])
  }

  const refreshStatus = async () => {
    if (statusInFlight || disposed) return
    statusInFlight = true
    try {
      const res = await api.search.status()
      if (!disposed) setStatus(res)
    } catch (err) {
      if (!disposed) setError(errorMessage(err))
    } finally {
      statusInFlight = false
    }
  }

  onMount(() => {
    void refreshStatus()
    void api.project
      .list()
      .then((res) => {
        if (!disposed && Array.isArray(res)) setProjects(res as ProjectOption[])
      })
      .catch(() => {})
  })

  const hasStatus = createMemo(() => status() !== undefined)
  const isEnabled = createMemo(() => !!status()?.enabled)
  const isIndexing = createMemo(() => status()?.state === "indexing")

  createEffect(() => {
    if (!isIndexing()) return
    let stopped = false
    let timer: number | undefined
    const schedule = () => {
      timer = window.setTimeout(() => {
        void (async () => {
          if (stopped || disposed) return
          await refreshStatus()
          if (!stopped && !disposed && status()?.state === "indexing") {
            schedule()
          }
        })()
      }, 1000)
    }
    schedule()
    onCleanup(() => {
      stopped = true
      if (timer !== undefined) window.clearTimeout(timer)
    })
  })

  createEffect(() => {
    const q = inputQuery().trim()
    const timer = window.setTimeout(() => {
      setActiveQuery(q)
    }, 220)
    onCleanup(() => window.clearTimeout(timer))
  })

  let searchSeq = 0
  createEffect(() => {
    const enabled = isEnabled()
    const q = activeQuery()
    const r = role()
    const pid = projectID()
    const from = fromTimestamp()
    const s = sort()
    const g = groupBy()

    if (!enabled || !q) {
      setResults(undefined)
      setSearching(false)
      return
    }

    const seq = ++searchSeq
    setSearching(true)
    setError("")
    void api.search
      .messages({
        q,
        role: r,
        projectID: pid || undefined,
        from: from || undefined,
        sort: s,
        groupBy: g,
        limit: 50,
      })
      .then((res) => {
        if (disposed || seq !== searchSeq) return
        setResults(res)
        if (res.totalHits > 0) recordRecentQuery(q)
        void refreshStatus()
      })
      .catch((err) => {
        if (disposed || seq !== searchSeq) return
        setError(errorMessage(err))
      })
      .finally(() => {
        if (!disposed && seq === searchSeq) setSearching(false)
      })
  })

  const runAction = async (fn: () => Promise<unknown>) => {
    if (busy()) return
    setBusy(true)
    setError("")
    try {
      const next = await fn()
      if (!disposed) {
        if (next && typeof next === "object" && "enabled" in next) {
          setStatus(next as SearchStatusData)
        } else {
          await refreshStatus()
        }
      }
    } catch (err) {
      if (!disposed) setError(errorMessage(err))
    } finally {
      if (!disposed) setBusy(false)
    }
  }

  const handleEnable = () => void runAction(() => api.search.settings.update({ enabled: true }))
  const handleDisable = () => void runAction(() => api.search.settings.update({ enabled: false }))
  const handleRebuild = () => void runAction(() => api.search.rebuild())
  const handleClear = () =>
    void runAction(async () => {
      const next = await api.search.index.clear()
      setStatsOpen(false)
      setInputQuery("")
      setActiveQuery("")
      setResults(undefined)
      return next
    })

  const jumpToSession = (sessionID: string, messageID?: string) => {
    navigate(sessionHref(props.serverKey, sessionID, messageID ? { messageID } : undefined))
  }

  const toggleExpand = (sessionID: string) => {
    setExpandedSessions((prev) => ({ ...prev, [sessionID]: !prev[sessionID] }))
  }

  const roleLabel = (r: string) => {
    if (r === "user") return t("search.result.roleUser")
    if (r === "assistant") return t("search.result.roleAssistant")
    return t("search.result.roleTitle")
  }

  const statusPillText = createMemo(() => {
    const st = status()
    if (!st) return ""
    if (!st.enabled) return t("search.status.disabled")
    if (st.state === "indexing") return t("search.status.indexing", { percent: st.progress.percent.toFixed(0) })
    if (st.state === "error") return t("search.status.error")
    return `${t("search.status.ready")} · ${st.index.indexedDocs.toLocaleString()} · ${formatBytes(st.index.diskBytes)}`
  })

  const statusDotColor = createMemo(() => {
    const st = status()
    if (!st || !st.enabled) return "var(--v2-text-text-faint, #94a3b8)"
    if (st.state === "ready") return "var(--icon-success-base, #22c55e)"
    if (st.state === "indexing") return "var(--icon-warning-base, #f59e0b)"
    if (st.state === "error") return "var(--icon-critical-base, #ef4444)"
    return "var(--v2-text-text-faint, #94a3b8)"
  })

  return (
    <>
      {/* Header */}
      <header class="flex flex-wrap items-center justify-between gap-2.5 border-b border-border-weak-base px-3 py-2.5 sm:gap-3 sm:px-4 sm:py-3">
        <div class="flex min-w-0 flex-wrap items-center gap-2 sm:gap-2.5">
          <Icon name="magnifying-glass" class="shrink-0 text-v2-icon-icon-muted" />
          <h1 class="text-base font-medium text-v2-text-text-base">{t("search.title")}</h1>
          <Show when={hasStatus()}>
            <span
              class="inline-flex max-w-full items-center gap-1.5 truncate rounded-full border border-border-weak-base px-2.5 py-0.5 text-xs text-v2-text-text-muted"
              data-testid="search-status-pill"
            >
              <span
                class="size-1.5 shrink-0 rounded-full"
                classList={{
                  "animate-pulse": isEnabled() && status()?.state === "indexing",
                }}
                style={{ "background-color": statusDotColor() }}
              />
              <span class="truncate">{statusPillText()}</span>
            </span>
          </Show>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <Show when={props.servers.length > 1}>
            <select
              aria-label={t("search.server")}
              class="max-w-full min-w-0 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-xs text-v2-text-text-base"
              value={props.serverKey}
              onChange={(event) => props.onSelectServer(event.currentTarget.value)}
            >
              <For each={props.servers}>
                {(conn) => <option value={ServerConnection.key(conn)}>{props.serverLabel(conn)}</option>}
              </For>
            </select>
          </Show>
          <Show when={isEnabled()}>
            <Button size="small" variant="outline" onClick={() => setStatsOpen((open) => !open)}>
              <Icon name="sliders" size="small" />
              <span>{t("search.status.togglePanel")}</span>
            </Button>
          </Show>
        </div>
      </header>

      <Show when={error()}>
        {(detail) => (
          <div
            role="alert"
            class="break-words border-b border-border-weak-base px-3 py-2 text-xs text-v2-state-fg-danger sm:px-4"
            style={{ "background-color": "rgba(239, 68, 68, 0.12)" }}
          >
            {t("search.error.failed")} {detail()}
          </div>
        )}
      </Show>

      <Show when={hasStatus()}>
        <Show
          when={isEnabled()}
          fallback={
            /* Disabled onboarding view */
            <div class="flex min-h-0 flex-1 items-start justify-center overflow-y-auto p-3 sm:items-center sm:p-6" data-scrollable>
              <div class="w-full max-w-xl rounded-xl border border-border-weak-base bg-surface-raised-base/40 p-4 sm:p-6">
                <div class="mb-2 flex items-center gap-2 text-base font-medium text-v2-text-text-base">
                  <Icon name="magnifying-glass" />
                  <span>{t("search.disabled.heading")}</span>
                </div>
                <p class="text-sm leading-relaxed text-v2-text-text-muted">{t("search.disabled.description")}</p>

                <div class="mt-4 space-y-2 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-3.5 text-xs text-v2-text-text-muted">
                  <div>
                    {t("search.disabled.dbOverview", {
                      messages: (status()?.index.totalDBMessages ?? 0).toLocaleString(),
                      sessions: (status()?.index.totalDBSessions ?? 0).toLocaleString(),
                    })}
                  </div>
                  <Show when={(status()?.index.indexExists ?? false) && (status()?.index.diskBytes ?? 0) > 0}>
                    <div class="text-v2-text-text-base">
                      {t("search.disabled.preserved", { size: formatBytes(status()?.index.diskBytes ?? 0) })}
                    </div>
                  </Show>
                </div>

                <div class="mt-5 flex flex-wrap items-center gap-2.5">
                  <Button size="small" variant="neutral" disabled={busy()} onClick={handleEnable}>
                    {t("search.disabled.enable")}
                  </Button>
                  <Show when={status()?.index.indexExists}>
                    <Button size="small" variant="ghost-danger" disabled={busy()} onClick={handleClear}>
                      {t("search.disabled.clearPreserved")}
                    </Button>
                  </Show>
                </div>
              </div>
            </div>
          }
        >
          {/* Indexing progress banner */}
          <Show when={isIndexing()}>
            <div
              class="border-b border-border-weak-base px-4 py-2.5 text-xs"
              style={{ "background-color": "rgba(245, 158, 11, 0.12)" }}
            >
              <div class="flex flex-wrap items-center justify-between gap-2 text-v2-text-text-base">
                <span>
                  {t("search.banner.indexing", {
                    done: (status()?.progress.processedRows ?? 0).toLocaleString(),
                    total: (status()?.progress.totalRows ?? 0).toLocaleString(),
                    percent: (status()?.progress.percent ?? 0).toFixed(1),
                    rate: (status()?.progress.docsPerSecond ?? 0).toFixed(0),
                  })}
                </span>
                <span class="font-mono text-v2-text-text-muted">
                  {formatBytes(status()?.index.diskBytes ?? 0)}
                </span>
              </div>
              <div class="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-border-weak-base">
                <div
                  class="h-full rounded-full transition-[width] duration-300"
                  style={{
                    width: `${Math.min(100, Math.max(2, status()?.progress.percent ?? 0))}%`,
                    "background-color": "var(--icon-warning-base, #f59e0b)",
                  }}
                />
              </div>
            </div>
          </Show>

          {/* Collapsible Stats & Management Panel */}
          <Show when={statsOpen() && hasStatus()}>
            <SearchStatsPanel
              status={status()!}
              busy={busy()}
              onRefresh={() => void refreshStatus()}
              onDisable={handleDisable}
              onRebuild={handleRebuild}
              onClear={handleClear}
            />
          </Show>

          {/* Search Input & Filter Bar */}
          <div class="flex flex-col gap-2.5 border-b border-border-weak-base px-3 py-2.5 sm:px-4 sm:py-3">
            <form
              class="flex items-center gap-2"
              onSubmit={(event) => {
                event.preventDefault()
                const q = inputQuery().trim()
                setActiveQuery(q)
                if (q) recordRecentQuery(q)
              }}
            >
              <div class="relative flex min-w-0 flex-1 items-center">
                <Icon
                  name="magnifying-glass"
                  size="small"
                  class="pointer-events-none absolute left-3 text-v2-icon-icon-muted"
                />
                <input
                  type="text"
                  data-testid="global-search-input"
                  class="w-full min-w-0 rounded-lg border border-border-weak-base bg-v2-background-bg-deep py-2 pl-9 pr-9 text-base text-v2-text-text-base placeholder:text-v2-text-text-muted outline-none transition-colors focus:border-v2-border-border-focus sm:text-sm"
                  style={{
                    color: "var(--v2-text-text-base)",
                    "caret-color": "var(--v2-text-text-accent, #38bdf8)",
                  }}
                  placeholder={t("search.placeholder")}
                  value={inputQuery()}
                  onInput={(event) => setInputQuery(event.currentTarget.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Escape") {
                      setInputQuery("")
                      setActiveQuery("")
                    }
                  }}
                />
                <Show when={inputQuery()}>
                  <button
                    type="button"
                    aria-label={t("common.clear")}
                    class="absolute right-2.5 inline-flex size-5 items-center justify-center rounded text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
                    onClick={() => {
                      setInputQuery("")
                      setActiveQuery("")
                    }}
                  >
                    <IconX class="size-3.5" />
                  </button>
                </Show>
              </div>
              <Button type="submit" size="small" variant="neutral" class="shrink-0" disabled={!inputQuery().trim()}>
                {t("search.submit")}
              </Button>
            </form>

            <div class="grid grid-cols-2 gap-1.5 text-xs sm:flex sm:flex-wrap sm:items-center sm:gap-2">
              <select
                aria-label={t("search.filter.role")}
                class="min-w-0 w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1.5 text-v2-text-text-base sm:w-auto sm:py-1"
                value={role()}
                onChange={(e) => setRole(e.currentTarget.value as RoleFilter)}
              >
                <option value="all">{t("search.filter.roleAll")}</option>
                <option value="user">{t("search.filter.roleUser")}</option>
                <option value="assistant">{t("search.filter.roleAssistant")}</option>
              </select>

              <select
                aria-label={t("search.filter.project")}
                class="min-w-0 w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1.5 text-v2-text-text-base sm:w-auto sm:max-w-[200px] sm:py-1"
                value={projectID()}
                onChange={(e) => setProjectID(e.currentTarget.value)}
              >
                <option value="">{t("search.filter.projectAll")}</option>
                <For each={projects()}>
                  {(p) => <option value={p.id}>{p.name || p.canonical || p.id}</option>}
                </For>
              </select>

              <select
                aria-label={t("search.filter.time")}
                class="min-w-0 w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1.5 text-v2-text-text-base sm:w-auto sm:py-1"
                value={timeRange()}
                onChange={(e) => setTimeRange(e.currentTarget.value as TimeRange)}
              >
                <option value="all">{t("search.filter.timeAll")}</option>
                <option value="7d">{t("search.filter.time7d")}</option>
                <option value="30d">{t("search.filter.time30d")}</option>
                <option value="90d">{t("search.filter.time90d")}</option>
              </select>

              <select
                aria-label={t("search.filter.sort")}
                class="min-w-0 w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1.5 text-v2-text-text-base sm:w-auto sm:py-1"
                value={sort()}
                onChange={(e) => setSort(e.currentTarget.value as SortMode)}
              >
                <option value="relevance">{t("search.filter.sortRelevance")}</option>
                <option value="newest">{t("search.filter.sortNewest")}</option>
              </select>

              <select
                aria-label={t("search.filter.view")}
                class="col-span-2 min-w-0 w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1.5 text-v2-text-text-base sm:col-span-1 sm:w-auto sm:py-1"
                value={groupBy()}
                onChange={(e) => setGroupBy(e.currentTarget.value as ViewMode)}
              >
                <option value="session">{t("search.filter.viewSession")}</option>
                <option value="message">{t("search.filter.viewMessage")}</option>
              </select>

              {/* Compact live telemetry summary right next to filters */}
              <div class="ml-auto hidden items-center gap-3 font-mono text-[11px] text-v2-text-text-muted lg:flex">
                <span>
                  {t("search.stats.hitRate")}: {(status()?.query.hitRate ?? 0).toFixed(1)}% (
                  {status()?.query.hitQueries ?? 0}/{status()?.query.totalQueries ?? 0})
                </span>
                <span>
                  {t("search.stats.diskUsage")}: {formatBytes(status()?.index.diskBytes ?? 0)}
                </span>
              </div>
            </div>
          </div>

          {/* Results Area */}
          <div class="min-h-0 flex-1 overflow-y-auto px-3 py-3 sm:px-4 sm:py-4" data-scrollable>
            <Show
              when={activeQuery()}
              fallback={
                /* Default Discovery View: Index Overview + Recent Queries + Latest Sessions */
                <div class="mx-auto flex max-w-4xl flex-col gap-5">
                  {/* Index Overview Cards */}
                  <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                    <div class="flex items-center gap-3 rounded-lg border border-border-weak-base bg-v2-background-bg-deep/70 px-3.5 py-2.5">
                      <IconMessageSquare
                        class="size-4 shrink-0"
                        style={{ color: "var(--icon-info-base, #38bdf8)" }}
                      />
                      <div class="min-w-0">
                        <div class="text-[11px] text-v2-text-text-muted">{t("search.stats.indexedDocs")}</div>
                        <div class="font-mono text-sm font-semibold text-v2-text-text-base">
                          {(status()?.index.indexedDocs ?? 0).toLocaleString()}
                        </div>
                      </div>
                    </div>
                    <div class="flex items-center gap-3 rounded-lg border border-border-weak-base bg-v2-background-bg-deep/70 px-3.5 py-2.5">
                      <IconMessagesSquare
                        class="size-4 shrink-0"
                        style={{ color: "var(--icon-success-base, #22c55e)" }}
                      />
                      <div class="min-w-0">
                        <div class="text-[11px] text-v2-text-text-muted">{t("search.stats.sessions")}</div>
                        <div class="font-mono text-sm font-semibold text-v2-text-text-base">
                          {(status()?.index.indexedSessions ?? 0).toLocaleString()}
                        </div>
                      </div>
                    </div>
                    <div class="flex items-center gap-3 rounded-lg border border-border-weak-base bg-v2-background-bg-deep/70 px-3.5 py-2.5">
                      <IconDatabase
                        class="size-4 shrink-0"
                        style={{ color: "var(--icon-warning-base, #f59e0b)" }}
                      />
                      <div class="min-w-0">
                        <div class="text-[11px] text-v2-text-text-muted">{t("search.stats.diskUsage")}</div>
                        <div class="font-mono text-sm font-semibold text-v2-text-text-base">
                          {formatBytes(status()?.index.diskBytes ?? 0)}
                        </div>
                      </div>
                    </div>
                  </div>

                  {/* Recent Search Queries */}
                  <Show when={recentQueries().length > 0}>
                    <div class="flex flex-col gap-2">
                      <div class="flex items-center justify-between">
                        <span class="flex items-center gap-1.5 text-xs font-medium text-v2-text-text-muted">
                          <IconClock class="size-3.5" />
                          {t("search.recent.queries")}
                        </span>
                        <button
                          type="button"
                          class="text-[11px] text-v2-text-text-muted hover:text-v2-text-text-base hover:underline"
                          onClick={clearRecentQueries}
                        >
                          {t("search.recent.clearQueries")}
                        </button>
                      </div>
                      <div class="flex flex-wrap gap-1.5">
                        <For each={recentQueries()}>
                          {(q) => (
                            <button
                              type="button"
                              class="rounded-full border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1 text-xs text-v2-text-text-base transition-colors hover:bg-surface-base-hover"
                              onClick={() => {
                                setInputQuery(q)
                                setActiveQuery(q)
                              }}
                            >
                              {q}
                            </button>
                          )}
                        </For>
                      </div>
                    </div>
                  </Show>

                  {/* Latest Active Sessions */}
                  <div class="flex flex-col gap-2">
                    <div class="flex items-center justify-between">
                      <span class="text-xs font-medium text-v2-text-text-muted">
                        {t("search.recent.sessions")}
                      </span>
                      <span class="text-[11px] text-v2-text-text-muted">
                        {t("search.result.emptyPrompt")}
                      </span>
                    </div>

                    <Show
                      when={!recentSessionsQuery.isPending}
                      fallback={
                        <div class="py-8 text-center text-xs text-v2-text-text-muted">
                          {t("search.result.loading")}
                        </div>
                      }
                    >
                      <Show
                        when={filteredRecentSessions().length > 0}
                        fallback={
                          <div class="rounded-lg border border-border-weak-base py-8 text-center text-xs text-v2-text-text-muted">
                            {t("search.recent.empty")}
                          </div>
                        }
                      >
                        <div class="divide-y divide-border-weak-base overflow-hidden rounded-xl border border-border-weak-base bg-v2-background-bg-deep/50">
                          <For each={filteredRecentSessions()}>
                            {(session) => {
                              const projectLabel = () =>
                                projectNameById().get(session.projectID) || dirBasename(session.location?.directory)
                              const updatedAt = () => session.time?.updated || session.time?.created || 0
                              return (
                                <button
                                  type="button"
                                  class="flex w-full items-center justify-between gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-base-hover"
                                  onClick={() => jumpToSession(session.id)}
                                >
                                  <div class="flex min-w-0 flex-1 items-center gap-2">
                                    <span class="truncate text-sm font-medium text-v2-text-text-base">
                                      {session.title || t("search.result.untitled")}
                                    </span>
                                    <Show when={projectLabel()}>
                                      <span class="shrink-0 truncate rounded border border-border-weak-base px-1.5 py-0.5 text-[11px] text-v2-text-text-muted">
                                        {projectLabel()}
                                      </span>
                                    </Show>
                                    <Show when={session.outcome === "failed"}>
                                      <span
                                        class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium"
                                        style={{
                                          "background-color": "rgba(239, 68, 68, 0.16)",
                                          color: "var(--icon-critical-base, #ef4444)",
                                        }}
                                      >
                                        {t("search.status.error")}
                                      </span>
                                    </Show>
                                  </div>
                                  <span class="shrink-0 font-mono text-[11px] text-v2-text-text-muted">
                                    {formatTimestamp(updatedAt())}
                                  </span>
                                </button>
                              )
                            }}
                          </For>
                        </div>
                      </Show>
                    </Show>
                  </div>
                </div>
              }
            >
              <Show when={searching() && !results()}>
                <p role="status" class="py-6 text-center text-sm text-v2-text-text-muted">
                  {t("search.result.loading")}
                </p>
              </Show>

              <Show when={results()}>
                {(res) => (
                  <>
                    <div class="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-v2-text-text-muted">
                      <span data-testid="search-result-summary">
                        {t("search.result.summary", {
                          hits: res().totalHits.toLocaleString(),
                          sessions: res().totalSessions.toLocaleString(),
                          ms: res().tookMs.toFixed(1),
                        })}
                      </span>
                      <Show when={res().partial}>
                        <span style={{ color: "var(--icon-warning-base, #f59e0b)" }}>
                          {t("search.banner.partialResult", { percent: res().progressPercent.toFixed(0) })}
                        </span>
                      </Show>
                    </div>

                    <Show
                      when={res().totalHits > 0}
                      fallback={
                        <div class="py-12 text-center text-sm text-v2-text-text-muted">
                          {t("search.result.noMatches", { query: res().query })}
                        </div>
                      }
                    >
                      <Show
                        when={groupBy() === "session"}
                        fallback={
                          /* Flat Message View */
                          <div class="space-y-2">
                            <For each={res().messages}>
                              {(msg) => (
                                <button
                                  type="button"
                                  class="block w-full rounded-lg border border-border-weak-base bg-surface-raised-base/30 p-3 text-left transition-colors hover:bg-surface-base-hover"
                                  onClick={() => jumpToSession(msg.sessionID, msg.turnMessageID || undefined)}
                                >
                                  <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2 text-xs text-v2-text-text-muted">
                                    <div class="flex min-w-0 flex-wrap items-center gap-1.5 sm:gap-2">
                                      <span
                                        class="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium"
                                        style={
                                          msg.role === "user"
                                            ? {
                                                "background-color": "rgba(56, 189, 248, 0.16)",
                                                color: "var(--icon-info-base, #38bdf8)",
                                              }
                                            : msg.role === "assistant"
                                              ? {
                                                  "background-color": "rgba(34, 197, 94, 0.16)",
                                                  color: "var(--icon-success-base, #22c55e)",
                                                }
                                              : {
                                                  "background-color": "rgba(245, 158, 11, 0.16)",
                                                  color: "var(--icon-warning-base, #f59e0b)",
                                                }
                                        }
                                      >
                                        {roleLabel(msg.role)}
                                      </span>
                                      <span class="min-w-0 truncate font-medium text-v2-text-text-base">
                                        {msg.sessionTitle || t("search.result.untitled")}
                                      </span>
                                      <Show when={msg.projectName}>
                                        <span class="max-w-full truncate rounded border border-border-weak-base px-1.5 py-0.5 text-[11px]">
                                          {msg.projectName}
                                        </span>
                                      </Show>
                                    </div>
                                    <div class="flex flex-wrap items-center gap-2 font-mono text-[11px]">
                                      <span>{t("search.result.score", { score: msg.score.toFixed(2) })}</span>
                                      <span>{formatTimestamp(msg.created)}</span>
                                    </div>
                                  </div>
                                  <div class="break-words text-sm leading-relaxed text-v2-text-text-base">
                                    <HighlightedText segments={msg.snippet} />
                                  </div>
                                </button>
                              )}
                            </For>
                          </div>
                        }
                      >
                        {/* Session Grouped View */}
                        <div class="space-y-3">
                          <For each={res().sessions}>
                            {(group) => {
                              const isExpanded = () => !!expandedSessions()[group.sessionID]
                              const visibleMatches = () =>
                                isExpanded() ? group.matches : group.matches.slice(0, 2)
                              const hiddenCount = () => Math.max(0, group.matches.length - visibleMatches().length)

                              return (
                                <article
                                  data-testid="search-session-card"
                                  class="overflow-hidden rounded-xl border border-border-weak-base bg-surface-raised-base/25"
                                >
                                  <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border-weak-base px-3 py-2 sm:px-3.5 sm:py-2.5">
                                    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1.5 sm:gap-2">
                                      <button
                                        type="button"
                                        class="max-w-full truncate text-left text-sm font-medium text-v2-text-text-base hover:underline"
                                        onClick={() =>
                                          jumpToSession(
                                            group.sessionID,
                                            group.matches[0]?.turnMessageID || undefined,
                                          )
                                        }
                                      >
                                        <HighlightedText
                                          segments={group.titleHighlights}
                                          fallback={group.sessionTitle || t("search.result.untitled")}
                                        />
                                      </button>
                                      <Show when={group.titleMatched}>
                                        <span
                                          class="rounded px-1.5 py-0.5 text-[11px] font-medium"
                                          style={{
                                            "background-color": "rgba(245, 158, 11, 0.16)",
                                            color: "var(--icon-warning-base, #f59e0b)",
                                          }}
                                        >
                                          {t("search.result.titleMatched")}
                                        </span>
                                      </Show>
                                      <Show when={group.projectName}>
                                        <span class="max-w-full truncate rounded border border-border-weak-base px-1.5 py-0.5 text-[11px] text-v2-text-text-muted">
                                          {group.projectName}
                                        </span>
                                      </Show>
                                      <span class="text-xs text-v2-text-text-muted">
                                        {t("search.result.hitsBadge", { count: group.hitCount })}
                                      </span>
                                    </div>

                                    <div class="flex w-full items-center justify-between gap-2 text-xs text-v2-text-text-muted sm:w-auto sm:justify-end sm:gap-2.5">
                                      <span class="font-mono text-[11px]">
                                        {t("search.result.score", { score: group.score.toFixed(2) })}
                                      </span>
                                      <span class="hidden text-[11px] sm:inline">
                                        {formatTimestamp(group.updatedAt)}
                                      </span>
                                      <Button
                                        size="small"
                                        variant="outline"
                                        onClick={() =>
                                          jumpToSession(
                                            group.sessionID,
                                            group.matches[0]?.turnMessageID || undefined,
                                          )
                                        }
                                      >
                                        {t("search.result.openSession")}
                                      </Button>
                                    </div>
                                  </div>

                                  <Show when={group.matches.length > 0}>
                                    <div class="divide-y divide-border-weak-base/70">
                                      <For each={visibleMatches()}>
                                        {(match) => (
                                          <button
                                            type="button"
                                            class="flex w-full flex-col gap-1.5 px-3 py-2.5 text-left transition-colors hover:bg-surface-base-hover sm:flex-row sm:items-start sm:gap-2.5 sm:px-3.5"
                                            onClick={() =>
                                              jumpToSession(match.sessionID, match.turnMessageID || undefined)
                                            }
                                          >
                                            <div class="flex w-full items-center justify-between gap-2 sm:w-auto sm:shrink-0">
                                              <span
                                                class="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium sm:mt-0.5"
                                                style={
                                                  match.role === "user"
                                                    ? {
                                                        "background-color": "rgba(56, 189, 248, 0.16)",
                                                        color: "var(--icon-info-base, #38bdf8)",
                                                      }
                                                    : {
                                                        "background-color": "rgba(34, 197, 94, 0.16)",
                                                        color: "var(--icon-success-base, #22c55e)",
                                                      }
                                                }
                                              >
                                                {roleLabel(match.role)}
                                              </span>
                                              <span class="shrink-0 font-mono text-[11px] text-v2-text-text-muted sm:hidden">
                                                {formatTimestamp(match.created)}
                                              </span>
                                            </div>
                                            <div class="min-w-0 flex-1 break-words text-sm leading-relaxed text-v2-text-text-base">
                                              <HighlightedText segments={match.snippet} />
                                            </div>
                                            <span class="hidden shrink-0 font-mono text-[11px] text-v2-text-text-muted sm:inline">
                                              {formatTimestamp(match.created)}
                                            </span>
                                          </button>
                                        )}
                                      </For>
                                    </div>
                                  </Show>

                                  <Show when={group.matches.length > 2}>
                                    <div class="border-t border-border-weak-base/70 px-3.5 py-1.5">
                                      <button
                                        type="button"
                                        class="text-xs text-v2-text-text-muted hover:text-v2-text-text-base hover:underline"
                                        onClick={() => toggleExpand(group.sessionID)}
                                      >
                                        {isExpanded()
                                          ? t("search.result.showLess")
                                          : t("search.result.showMore", { count: hiddenCount() })}
                                      </button>
                                    </div>
                                  </Show>
                                </article>
                              )
                            }}
                          </For>
                        </div>
                      </Show>
                    </Show>
                  </>
                )}
              </Show>
            </Show>
          </div>
        </Show>
      </Show>
    </>
  )
}
