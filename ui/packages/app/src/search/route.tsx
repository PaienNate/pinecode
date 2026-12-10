import { createEffect, createMemo, createSignal, For, onCleanup, onMount, Show } from "solid-js"
import { Title } from "@solidjs/meta"
import { useNavigate } from "@solidjs/router"
import { Button } from "@opencode/ui/button"
import { Icon } from "@opencode/ui/icon"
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

const errorMessage = (error: unknown) => (error instanceof Error ? error.message : String(error))

function HighlightedText(props: { segments: HighlightSegment[]; fallback?: string }) {
  return (
    <Show when={props.segments.length > 0} fallback={<span>{props.fallback ?? ""}</span>}>
      <span>
        <For each={props.segments}>
          {(seg) => (
            <Show when={seg.match} fallback={<span>{seg.text}</span>}>
              <mark class="rounded bg-amber-300/60 px-0.5 text-inherit dark:bg-amber-500/35">{seg.text}</mark>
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
    <section class="mx-2 mb-2 mt-2 flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-xl bg-v2-background-bg-base shadow-[var(--v2-elevation-raised)]">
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

  // Plain signals instead of createResource so background status polling and searches
  // never trigger outer <Suspense> boundaries or unmount/remount the UI.
  const [status, setStatus] = createSignal<SearchStatusData | undefined>(undefined)
  const [projects, setProjects] = createSignal<ProjectOption[]>([])
  const [results, setResults] = createSignal<SearchMessagesPayload | undefined>(undefined)
  const [searching, setSearching] = createSignal(false)

  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal("")
  const [statsOpen, setStatsOpen] = createSignal(false)

  const [inputQuery, setInputQuery] = createSignal("")
  const [activeQuery, setActiveQuery] = createSignal("")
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

  const refreshStatus = async () => {
    if (statusInFlight || disposed) return
    statusInFlight = true
    try {
      const res = await api.search.status()
      if (!disposed) setStatus(res as unknown as SearchStatusData)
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

  // Primitive boolean memos prevent DOM teardown or effect restarts when status numbers tick.
  const hasStatus = createMemo(() => status() !== undefined)
  const isEnabled = createMemo(() => !!status()?.enabled)
  const isIndexing = createMemo(() => status()?.state === "indexing")

  // Sequential polling while historical indexing is running (never overlaps, zero flicker).
  createEffect(() => {
    if (!isIndexing()) return
    let stopped = false
    let timer: number | undefined
    const schedule = () => {
      timer = window.setTimeout(async () => {
        if (stopped || disposed) return
        await refreshStatus()
        if (!stopped && !disposed && status()?.state === "indexing") {
          schedule()
        }
      }, 1000)
    }
    schedule()
    onCleanup(() => {
      stopped = true
      if (timer !== undefined) window.clearTimeout(timer)
    })
  })

  // Debounce live search when user types.
  createEffect(() => {
    const q = inputQuery().trim()
    const timer = window.setTimeout(() => {
      setActiveQuery(q)
    }, 220)
    onCleanup(() => window.clearTimeout(timer))
  })

  const fromTimestamp = createMemo(() => {
    const range = timeRange()
    if (range === "all") return ""
    const days = range === "7d" ? 7 : range === "30d" ? 30 : 90
    return String(Date.now() - days * 86_400_000)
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
        setResults(res as unknown as SearchMessagesPayload)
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

  return (
    <>
      {/* Header */}
      <header class="flex flex-wrap items-center justify-between gap-3 border-b border-border-weak-base px-4 py-3">
        <div class="flex items-center gap-2.5">
          <Icon name="magnifying-glass" class="text-v2-icon-icon-muted" />
          <h1 class="text-base font-medium text-v2-text-text-strong">{t("search.title")}</h1>
          <Show when={hasStatus()}>
            <span
              class="inline-flex items-center gap-1.5 rounded-full border border-border-weak-base px-2.5 py-0.5 text-xs text-v2-text-text-muted"
              data-testid="search-status-pill"
            >
              <span
                class="size-1.5 rounded-full"
                classList={{
                  "bg-emerald-500": isEnabled() && status()?.state === "ready",
                  "bg-amber-500 animate-pulse": isEnabled() && status()?.state === "indexing",
                  "bg-red-500": status()?.state === "error",
                  "bg-neutral-400": !isEnabled(),
                }}
              />
              {statusPillText()}
            </span>
          </Show>
        </div>

        <div class="flex items-center gap-2">
          <Show when={props.servers.length > 1}>
            <select
              aria-label={t("search.server")}
              class="rounded border border-border-weak-base bg-transparent px-2 py-1 text-xs"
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
          <div role="alert" class="border-b border-border-weak-base bg-red-500/10 px-4 py-2 text-xs text-text-critical-base">
            {t("search.error.failed")} {detail()}
          </div>
        )}
      </Show>

      <Show when={hasStatus()}>
        <Show
          when={isEnabled()}
          fallback={
            /* Disabled onboarding view */
            <div class="flex min-h-0 flex-1 items-center justify-center overflow-y-auto p-6" data-scrollable>
              <div class="w-full max-w-xl rounded-xl border border-border-weak-base bg-surface-raised-base/40 p-6">
                <div class="mb-2 flex items-center gap-2 text-base font-medium text-v2-text-text-strong">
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
                    <div class="text-v2-text-text-strong">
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
          {/* Indexing progress banner — updates numbers & bar width in place without remounting */}
          <Show when={isIndexing()}>
            <div class="border-b border-border-weak-base bg-amber-500/10 px-4 py-2.5 text-xs">
              <div class="flex flex-wrap items-center justify-between gap-2 text-v2-text-text-strong">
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
                  class="h-full rounded-full bg-amber-500 transition-[width] duration-300"
                  style={{ width: `${Math.min(100, Math.max(2, status()?.progress.percent ?? 0))}%` }}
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
          <div class="flex flex-col gap-2.5 border-b border-border-weak-base px-4 py-3">
            <form
              class="flex items-center gap-2"
              onSubmit={(event) => {
                event.preventDefault()
                setActiveQuery(inputQuery().trim())
              }}
            >
              <div class="relative flex flex-1 items-center">
                <Icon
                  name="magnifying-glass"
                  size="small"
                  class="pointer-events-none absolute left-3 text-v2-icon-icon-muted"
                />
                <input
                  type="search"
                  data-testid="global-search-input"
                  class="w-full rounded-lg border border-border-weak-base bg-transparent py-2 pl-9 pr-3 text-sm text-v2-text-text-strong outline-none focus:border-v2-border-border-focus"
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
              </div>
              <Button type="submit" size="small" variant="neutral" disabled={!inputQuery().trim()}>
                {t("search.submit")}
              </Button>
            </form>

            <div class="flex flex-wrap items-center gap-2 text-xs">
              <select
                aria-label={t("search.filter.role")}
                class="rounded border border-border-weak-base bg-transparent px-2 py-1 text-v2-text-text-strong"
                value={role()}
                onChange={(e) => setRole(e.currentTarget.value as RoleFilter)}
              >
                <option value="all">{t("search.filter.roleAll")}</option>
                <option value="user">{t("search.filter.roleUser")}</option>
                <option value="assistant">{t("search.filter.roleAssistant")}</option>
              </select>

              <select
                aria-label={t("search.filter.project")}
                class="max-w-[200px] rounded border border-border-weak-base bg-transparent px-2 py-1 text-v2-text-text-strong"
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
                class="rounded border border-border-weak-base bg-transparent px-2 py-1 text-v2-text-text-strong"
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
                class="rounded border border-border-weak-base bg-transparent px-2 py-1 text-v2-text-text-strong"
                value={sort()}
                onChange={(e) => setSort(e.currentTarget.value as SortMode)}
              >
                <option value="relevance">{t("search.filter.sortRelevance")}</option>
                <option value="newest">{t("search.filter.sortNewest")}</option>
              </select>

              <select
                aria-label={t("search.filter.view")}
                class="rounded border border-border-weak-base bg-transparent px-2 py-1 text-v2-text-text-strong"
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
          <div class="min-h-0 flex-1 overflow-y-auto px-4 py-3" data-scrollable>
            <Show
              when={activeQuery()}
              fallback={
                <div class="py-12 text-center text-sm text-v2-text-text-muted">{t("search.result.emptyPrompt")}</div>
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
                        <span class="text-amber-600 dark:text-amber-400">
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
                                    <div class="flex items-center gap-2">
                                      <span class="rounded bg-surface-raised-base px-1.5 py-0.5 font-medium text-v2-text-text-strong">
                                        {roleLabel(msg.role)}
                                      </span>
                                      <span class="font-medium text-v2-text-text-strong">
                                        {msg.sessionTitle || t("search.result.untitled")}
                                      </span>
                                      <Show when={msg.projectName}>
                                        <span class="rounded border border-border-weak-base px-1.5 py-0.5 text-[11px]">
                                          {msg.projectName}
                                        </span>
                                      </Show>
                                    </div>
                                    <div class="flex items-center gap-2 font-mono text-[11px]">
                                      <span>{t("search.result.score", { score: msg.score.toFixed(2) })}</span>
                                      <span>{formatTimestamp(msg.created)}</span>
                                    </div>
                                  </div>
                                  <div class="text-sm leading-relaxed text-v2-text-text-strong">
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
                                  <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border-weak-base px-3.5 py-2.5">
                                    <div class="flex min-w-0 flex-wrap items-center gap-2">
                                      <button
                                        type="button"
                                        class="truncate text-left text-sm font-medium text-v2-text-text-strong hover:underline"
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
                                        <span class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
                                          {t("search.result.titleMatched")}
                                        </span>
                                      </Show>
                                      <Show when={group.projectName}>
                                        <span class="rounded border border-border-weak-base px-1.5 py-0.5 text-[11px] text-v2-text-text-muted">
                                          {group.projectName}
                                        </span>
                                      </Show>
                                      <span class="text-xs text-v2-text-text-muted">
                                        {t("search.result.hitsBadge", { count: group.hitCount })}
                                      </span>
                                    </div>

                                    <div class="flex items-center gap-2.5 text-xs text-v2-text-text-muted">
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
                                            class="flex w-full items-start gap-2.5 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-base-hover"
                                            onClick={() =>
                                              jumpToSession(match.sessionID, match.turnMessageID || undefined)
                                            }
                                          >
                                            <span
                                              class="mt-0.5 shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium"
                                              classList={{
                                                "bg-blue-500/15 text-blue-700 dark:text-blue-300":
                                                  match.role === "user",
                                                "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300":
                                                  match.role === "assistant",
                                              }}
                                            >
                                              {roleLabel(match.role)}
                                            </span>
                                            <div class="min-w-0 flex-1 text-sm leading-relaxed text-v2-text-text-strong">
                                              <HighlightedText segments={match.snippet} />
                                            </div>
                                            <span class="shrink-0 font-mono text-[11px] text-v2-text-text-muted">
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
                                        class="text-xs text-v2-text-text-muted hover:text-v2-text-text-strong hover:underline"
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
