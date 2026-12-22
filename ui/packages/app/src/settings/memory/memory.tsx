import {
  type Config as MemoryConfig,
  type EmbeddingPreset,
  type Item as MemoryItem,
  type Proposal as MemoryProposal,
  type Run as MemoryRun,
} from "@opencode/client/promise"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitle } from "@opencode/ui/dialog"
import { Icon } from "@opencode/ui/icon"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { createEffect, createMemo, createSignal, For, Show, untrack, type Component, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { type ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { SettingsRow } from "@/settings/row"
import { errorMessage } from "@/shell/layout/helpers"
import { showToast } from "@/shell/notifications/toast"
import { MemoryWeightMap } from "./weight-map"
import "@/settings/settings.css"
import "./memory.css"

type SubView = "list" | "map" | "dream" | "settings"
type TierFilter = "" | "core" | "working" | "episodic" | "shadow"
type ScopeFilter = "" | "global" | "project"
type SortMode = "weight" | "recent" | "recalled" | "created"
type KindValue = "preference" | "correction" | "fact" | "decision" | "workflow"

function weightColor(weight: number, shadow: boolean): string {
  if (shadow) return "#94a3b8"
  if (weight >= 0.75) return "#10b981"
  if (weight >= 0.45) return "#6366f1"
  if (weight >= 0.2) return "#f59e0b"
  return "#94a3b8"
}

function budgetColor(used: number, budget: number): string {
  if (budget <= 0) return "#10b981"
  const ratio = used / budget
  if (ratio >= 0.9) return "#ef4444"
  if (ratio >= 0.7) return "#f59e0b"
  return "#10b981"
}

function formatTime(ms?: number): string {
  if (!ms || ms <= 0) return "—"
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function sameField(a: unknown, b: unknown) {
  if (Object.is(a, b)) return true
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false
  return a.every((item, index) => Object.is(item, b[index]))
}

function sameEntry(a: object, b: object) {
  const left = a as Record<string, unknown>
  const right = b as Record<string, unknown>
  return (
    Object.keys(right).every((key) => sameField(left[key], right[key])) &&
    Object.keys(left).every((key) => key in right)
  )
}

// Reuse the previous object for an unchanged entry so <For> keeps its DOM node. Refetches return fresh objects, and
// replacing every row at once makes Chromium's scroll anchoring jump the settings scroller back to the top.
function keepStable<T extends { id: string }>(previous: readonly T[] | undefined, next: readonly T[]): T[] {
  if (!previous?.length || !next.length) return next as T[]
  const known = new Map(previous.map((item) => [item.id, item]))
  let reused = false
  const merged = next.map((item) => {
    const old = known.get(item.id)
    if (!old || !sameEntry(old, item)) return item
    reused = true
    return old
  })
  return reused ? merged : (next as T[])
}

export const SettingsMemory: Component<{
  server: ServerConnection.Any
  active: boolean
  headerAction?: JSX.Element
}> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const queryClient = useQueryClient()
  const serverCtx = useServerCtx(() => props.server)

  const [subView, setSubView] = createSignal<SubView>("list")
  const [tierFilter, setTierFilter] = createSignal<TierFilter>("")
  const [scopeFilter, setScopeFilter] = createSignal<ScopeFilter>("")
  const [sortMode, setSortMode] = createSignal<SortMode>("weight")
  const [searchQuery, setSearchQuery] = createSignal("")

  const invalidateAll = async () => {
    const ctx = serverCtx()
    if (!ctx) return
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["memory.overview"] }),
      queryClient.invalidateQueries({ queryKey: ["memory.item.list"] }),
      queryClient.invalidateQueries({ queryKey: ["memory.dream.proposals"] }),
      queryClient.invalidateQueries({ queryKey: ["memory.dream.runs"] }),
    ])
  }

  const overviewQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ["memory.overview", ctx ? props.server : "off"] as const,
      queryFn: ctx && props.active ? () => ctx.sdk.api.memory.overview({}) : skipToken,
    }
  })

  const itemsQuery = useQuery(() => {
    const ctx = serverCtx()
    const tier = tierFilter()
    const scope = scopeFilter()
    const sort = sortMode()
    const q = searchQuery().trim()
    return {
      queryKey: ["memory.item.list", tier, scope, sort, q] as const,
      queryFn:
        ctx && props.active
          ? () =>
              ctx.sdk.api.memory.item.list({
                tier: tier || undefined,
                scope: scope || undefined,
                sort,
                q: q || undefined,
                limit: 200,
              })
          : skipToken,
    }
  })

  const proposalsQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ["memory.dream.proposals", "pending"] as const,
      queryFn: ctx && props.active ? () => ctx.sdk.api.memory.dream.proposals({ status: "pending", limit: 100 }) : skipToken,
    }
  })

  const runsQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ["memory.dream.runs"] as const,
      queryFn: ctx && props.active ? () => ctx.sdk.api.memory.dream.runs({ limit: 20 }) : skipToken,
    }
  })

  // Guard every query read with `isPending` to prevent Suspense flicker.
  const overview = () => (overviewQuery.isPending ? undefined : overviewQuery.data)
  const stats = () => overview()?.stats
  const remoteConfig = () => overview()?.config
  const presets = () => overview()?.presets ?? []
  const items = createMemo<MemoryItem[]>((previous) =>
    keepStable(previous, itemsQuery.isPending ? [] : (itemsQuery.data?.items ?? [])),
  )
  const proposals = createMemo<MemoryProposal[]>((previous) =>
    keepStable(previous, proposalsQuery.isPending ? [] : (proposalsQuery.data?.proposals ?? [])),
  )
  const runs = createMemo<MemoryRun[]>((previous) =>
    keepStable(previous, runsQuery.isPending ? [] : (runsQuery.data?.runs ?? [])),
  )

  const dreamRunMutation = useMutation(() => ({
    mutationFn: async () => {
      const ctx = serverCtx()
      if (!ctx) return undefined
      return ctx.sdk.api.memory.dream.run()
    },
    onSuccess: async (run) => {
      await invalidateAll()
      if (run?.status === "failed") {
        showToast({
          variant: "error",
          title: language.t("settings.memory.dream.failed"),
          description: run.error || run.summary || undefined,
        })
        return
      }
      showToast({
        variant: "success",
        title: language.t("settings.memory.dream.completed"),
        description: run?.summary || undefined,
      })
    },
    onError: (err) => {
      void invalidateAll()
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    },
  }))

  const weightMutation = useMutation(() => ({
    mutationFn: async (input: { itemID: string; delta: number }) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.item.weight(input)
    },
    onSuccess: () => void invalidateAll(),
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const quickUpdateMutation = useMutation(() => ({
    mutationFn: async (input: { itemID: string; importance?: number; pinned?: boolean; tier?: "core" | "working" | "episodic" | "shadow" }) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.item.update(input)
    },
    onSuccess: () => void invalidateAll(),
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const archiveMutation = useMutation(() => ({
    mutationFn: async (itemID: string) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.item.archive({ itemID, reason: language.t("settings.memory.archive.manualReason") })
    },
    onSuccess: () => {
      void invalidateAll()
      showToast({ variant: "success", title: language.t("settings.memory.toast.archived") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const restoreMutation = useMutation(() => ({
    mutationFn: async (itemID: string) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.item.restore({ itemID })
    },
    onSuccess: () => {
      void invalidateAll()
      showToast({ variant: "success", title: language.t("settings.memory.toast.restored") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const deleteMutation = useMutation(() => ({
    mutationFn: async (itemID: string) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.item.delete({ itemID })
    },
    onSuccess: () => {
      void invalidateAll()
      showToast({ variant: "success", title: language.t("settings.memory.toast.deleted") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const approveProposalMutation = useMutation(() => ({
    mutationFn: async (proposalID: string) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.dream.proposal.approve({ proposalID })
    },
    onSuccess: () => {
      void invalidateAll()
      showToast({ variant: "success", title: language.t("settings.memory.proposal.approved") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const rejectProposalMutation = useMutation(() => ({
    mutationFn: async (proposalID: string) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.dream.proposal.reject({ proposalID })
    },
    onSuccess: () => {
      void invalidateAll()
      showToast({ variant: "success", title: language.t("settings.memory.proposal.rejected") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const rebuildEmbeddingMutation = useMutation(() => ({
    mutationFn: async () => {
      const ctx = serverCtx()
      if (!ctx) return undefined
      return ctx.sdk.api.memory.embedding.rebuild()
    },
    onSuccess: (res) => {
      void invalidateAll()
      showToast({
        variant: "success",
        title: language.t("settings.memory.embedding.rebuilt", { count: res?.updated ?? 0 }),
      })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const openEditorDialog = (editing?: MemoryItem) => {
    const ctx = serverCtx()
    if (!ctx) return
    void dialog.show(() => (
      <MemoryEditDialog
        item={editing}
        onSave={async (payload) => {
          if (editing) {
            await ctx.sdk.api.memory.item.update({
              itemID: editing.id,
              title: payload.title,
              content: payload.content,
              scope: payload.scope,
              tier: payload.tier,
              kind: payload.kind,
              tags: payload.tags,
              importance: payload.importance,
              pinned: payload.pinned,
            })
            showToast({ variant: "success", title: language.t("settings.memory.toast.updated") })
          } else {
            await ctx.sdk.api.memory.item.create({
              title: payload.title,
              content: payload.content,
              scope: payload.scope,
              tier: payload.tier === "shadow" ? "working" : payload.tier,
              kind: payload.kind,
              tags: payload.tags,
              importance: payload.importance,
              pinned: payload.pinned,
            })
            showToast({ variant: "success", title: language.t("settings.memory.toast.created") })
          }
          await invalidateAll()
          dialog.close()
        }}
      />
    ))
  }

  const tierLabel = (tier: string) => {
    switch (tier) {
      case "core":
        return language.t("settings.memory.tier.core")
      case "working":
        return language.t("settings.memory.tier.working")
      case "episodic":
        return language.t("settings.memory.tier.episodic")
      case "shadow":
        return language.t("settings.memory.tier.shadow")
      default:
        return tier
    }
  }

  const kindLabel = (kind: string) => {
    switch (kind) {
      case "preference":
        return language.t("settings.memory.kind.preference")
      case "correction":
        return language.t("settings.memory.kind.correction")
      case "decision":
        return language.t("settings.memory.kind.decision")
      case "workflow":
        return language.t("settings.memory.kind.workflow")
      default:
        return language.t("settings.memory.kind.fact")
    }
  }

  const veracityLabel = (ver: string) => {
    switch (ver) {
      case "stated":
        return language.t("settings.memory.veracity.stated")
      case "confirmed":
        return language.t("settings.memory.veracity.confirmed")
      case "inferred":
        return language.t("settings.memory.veracity.inferred")
      case "tool":
        return language.t("settings.memory.veracity.tool")
      default:
        return ver
    }
  }

  const budgetPercent = createMemo(() => {
    const s = stats()
    if (!s || s.coreTokenBudget <= 0) return 0
    return Math.min(100, Math.round((s.coreTokensUsed / s.coreTokenBudget) * 100))
  })

  return (
    <div class="settings-tab">
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.memory.title")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">{language.t("settings.memory.description")}</span>
          </div>
          <div class="settings-tab-header-actions flex items-center gap-2">
            <Button size="small" variant="outline" onClick={() => openEditorDialog()}>
              <Icon name="plus" size="small" />
              <span>{language.t("settings.memory.action.new")}</span>
            </Button>
            <Button
              size="small"
              variant="contrast"
              disabled={dreamRunMutation.isPending || stats()?.dreamRunning}
              onClick={() => dreamRunMutation.mutate()}
            >
              <Icon name="brain" size="small" />
              <span>
                {dreamRunMutation.isPending || stats()?.dreamRunning
                  ? language.t("settings.memory.dream.running")
                  : language.t("settings.memory.dream.runNow")}
              </span>
            </Button>
            {props.headerAction}
          </div>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned">
        <div class="memory-page">
        {/* Hero: Core Token Budget + State Distribution + Embedding / Dream Health */}
        <div class="memory-hero">
          <div class="memory-budget-row">
            <div class="memory-budget-head">
              <span class="font-medium text-v2-text-text-base">{language.t("settings.memory.budget.title")}</span>
              <span class="text-v2-text-text-muted">
                {stats()?.coreTokensUsed ?? 0} / {stats()?.coreTokenBudget ?? 2000} tokens ({budgetPercent()}%)
              </span>
            </div>
            <div class="memory-budget-track">
              <div
                class="memory-budget-fill"
                style={{
                  width: `${budgetPercent()}%`,
                  background: budgetColor(stats()?.coreTokensUsed ?? 0, stats()?.coreTokenBudget ?? 2000),
                }}
              />
            </div>
          </div>

          <div class="memory-stat-pills">
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "list" && tierFilter() === ""}
              onClick={() => {
                setSubView("list")
                setTierFilter("")
              }}
            >
              <span>{language.t("settings.memory.filter.all")}</span>
              <Badge variant="neutral">{stats()?.totalCount ?? 0}</Badge>
            </button>
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "list" && tierFilter() === "core"}
              onClick={() => {
                setSubView("list")
                setTierFilter("core")
              }}
            >
              <span>{language.t("settings.memory.tier.core")}</span>
              <Badge variant="neutral">{stats()?.coreCount ?? 0}</Badge>
            </button>
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "list" && tierFilter() === "working"}
              onClick={() => {
                setSubView("list")
                setTierFilter("working")
              }}
            >
              <span>{language.t("settings.memory.tier.working")}</span>
              <Badge variant="neutral">{stats()?.workingCount ?? 0}</Badge>
            </button>
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "list" && tierFilter() === "episodic"}
              onClick={() => {
                setSubView("list")
                setTierFilter("episodic")
              }}
            >
              <span>{language.t("settings.memory.tier.episodic")}</span>
              <Badge variant="neutral">{stats()?.episodicCount ?? 0}</Badge>
            </button>
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "list" && tierFilter() === "shadow"}
              onClick={() => {
                setSubView("list")
                setTierFilter("shadow")
              }}
            >
              <span>{language.t("settings.memory.tier.shadow")}</span>
              <Badge variant="neutral">{stats()?.shadowCount ?? 0}</Badge>
            </button>
            <button
              type="button"
              class="memory-stat-pill"
              data-active={subView() === "dream"}
              onClick={() => setSubView("dream")}
            >
              <span>{language.t("settings.memory.tab.proposals")}</span>
              <Badge variant={(stats()?.pendingProposals ?? 0) > 0 ? "accent" : "neutral"}>
                {stats()?.pendingProposals ?? 0}
              </Badge>
            </button>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 text-12-regular text-v2-text-text-muted">
            <div class="flex flex-wrap items-center gap-3">
              <span>
                {stats()?.embeddingEnabled
                  ? language.t("settings.memory.status.embeddingOn", { model: stats()?.embeddingModel ?? "" })
                  : language.t("settings.memory.status.embeddingOff")}
              </span>
              <span>·</span>
              <span>
                {language.t("settings.memory.status.lastDream", {
                  time: formatTime(stats()?.lastDreamAt),
                  sessions: stats()?.sessionsSinceDream ?? 0,
                  min: stats()?.dreamMinSessions ?? 3,
                })}
              </span>
            </div>
            <Show when={(stats()?.staleEmbeddingCount ?? 0) > 0}>
              <Button
                size="small"
                variant="outline"
                disabled={rebuildEmbeddingMutation.isPending}
                onClick={() => rebuildEmbeddingMutation.mutate()}
              >
                {language.t("settings.memory.embedding.rebuildStale", { count: stats()?.staleEmbeddingCount ?? 0 })}
              </Button>
            </Show>
          </div>
        </div>

        {/* Sub-view Switcher */}
        <div class="memory-subnav">
          <div class="memory-tabs">
            <button type="button" class="memory-tab-btn" data-active={subView() === "list"} onClick={() => setSubView("list")}>
              {language.t("settings.memory.tab.list")}
            </button>
            <button type="button" class="memory-tab-btn" data-active={subView() === "map"} onClick={() => setSubView("map")}>
              {language.t("settings.memory.tab.map")}
            </button>
            <button type="button" class="memory-tab-btn" data-active={subView() === "dream"} onClick={() => setSubView("dream")}>
              <span>{language.t("settings.memory.tab.dream")}</span>
              <Show when={(stats()?.pendingProposals ?? 0) > 0}>
                <Badge variant="accent">{stats()?.pendingProposals}</Badge>
              </Show>
            </button>
            <button
              type="button"
              class="memory-tab-btn"
              data-active={subView() === "settings"}
              onClick={() => setSubView("settings")}
            >
              {language.t("settings.memory.tab.settings")}
            </button>
          </div>

          <Show when={subView() === "list" || subView() === "map"}>
            <div class="memory-filters">
              <input
                type="text"
                class="memory-input !w-52"
                value={searchQuery()}
                placeholder={language.t("settings.memory.search.placeholder")}
                onInput={(e) => setSearchQuery(e.currentTarget.value)}
              />
              <Select<{ value: ScopeFilter; label: string }>
                options={[
                  { value: "", label: language.t("settings.memory.scope.all") },
                  { value: "global", label: language.t("settings.memory.scope.global") },
                  { value: "project", label: language.t("settings.memory.scope.project") },
                ]}
                current={{
                  value: scopeFilter(),
                  label:
                    scopeFilter() === "global"
                      ? language.t("settings.memory.scope.global")
                      : scopeFilter() === "project"
                        ? language.t("settings.memory.scope.project")
                        : language.t("settings.memory.scope.all"),
                }}
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setScopeFilter(o.value)}
              />
              <Select<{ value: SortMode; label: string }>
                options={[
                  { value: "weight", label: language.t("settings.memory.sort.weight") },
                  { value: "recent", label: language.t("settings.memory.sort.recent") },
                  { value: "recalled", label: language.t("settings.memory.sort.recalled") },
                ]}
                current={{
                  value: sortMode(),
                  label:
                    sortMode() === "recent"
                      ? language.t("settings.memory.sort.recent")
                      : sortMode() === "recalled"
                        ? language.t("settings.memory.sort.recalled")
                        : language.t("settings.memory.sort.weight"),
                }}
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setSortMode(o.value)}
              />
            </div>
          </Show>
        </div>

        {/* View 1: Weight-driven Memory List */}
        <Show when={subView() === "list"}>
          <Show
            when={items().length > 0}
            fallback={
              <div class="p-8 text-center text-13-regular text-v2-text-text-muted border border-dashed border-v2-border-border-base rounded-lg">
                {language.t("settings.memory.empty")}
              </div>
            }
          >
            <div class="memory-list">
              <For each={items()}>
                {(item) => {
                  const pct = () => Math.round((item.effectiveWeight ?? 0) * 100)
                  const barCol = () => weightColor(item.effectiveWeight ?? 0, item.tier === "shadow")
                  return (
                    <div
                      class="memory-card"
                      data-shadow={item.tier === "shadow"}
                      data-pinned={item.pinned}
                    >
                      <div class="memory-weight-col" title={language.t("settings.memory.weight.tooltip")}>
                        <span class="memory-weight-num" style={{ color: barCol() }}>
                          {pct()}%
                        </span>
                        <div class="memory-weight-bar">
                          <div
                            class="memory-weight-bar-fill"
                            style={{
                              height: `${Math.max(8, pct())}%`,
                              background: barCol(),
                            }}
                          />
                        </div>
                      </div>

                      <div class="memory-card-body">
                        <div class="memory-card-top">
                          <div class="flex flex-wrap items-center gap-1.5">
                            <span class="memory-card-title">{item.title}</span>
                            <Show when={item.pinned}>
                              <Badge variant="accent">{language.t("settings.memory.pinned")}</Badge>
                            </Show>
                            <Badge variant="neutral">
                              {tierLabel(item.tier)}
                              {item.tier === "episodic" ? ` T${item.degradeTier}` : ""}
                            </Badge>
                            <Badge variant="neutral">{kindLabel(item.kind)}</Badge>
                            <Badge variant="neutral">
                              {item.scope === "project"
                                ? language.t("settings.memory.scope.project")
                                : language.t("settings.memory.scope.global")}
                            </Badge>
                          </div>
                          <span class="text-11-regular text-v2-text-text-muted font-mono">{item.id}</span>
                        </div>

                        <div class="memory-card-content">{item.content}</div>

                        <div class="memory-card-meta">
                          <span>{veracityLabel(item.veracity)}</span>
                          <span>·</span>
                          <span>
                            {language.t("settings.memory.weight.strength")}: {Math.round(item.strength * 100)}%
                          </span>
                          <span>·</span>
                          <span>{language.t("settings.memory.recalls", { count: item.recallCount })}</span>
                          <span>·</span>
                          <span>
                            {item.decayDaysRemaining < 0
                              ? language.t("settings.memory.decay.never")
                              : language.t("settings.memory.decay.days", { days: item.decayDaysRemaining })}
                          </span>
                          <span>·</span>
                          <span>~{item.tokenEstimate} tok</span>
                          <Show when={item.tags.length > 0}>
                            <span>·</span>
                            <For each={item.tags}>
                              {(tag) => <Badge variant="neutral">#{tag}</Badge>}
                            </For>
                          </Show>
                        </div>

                        <Show when={item.archiveReason}>
                          <div class="text-11-regular text-v2-text-text-muted">
                            {language.t("settings.memory.archive.reasonLabel")}: {item.archiveReason}
                          </div>
                        </Show>

                        <div class="memory-card-actions">
                          <div class="memory-slider-wrap">
                            <span>{language.t("settings.memory.weight.importance")}</span>
                            <input
                              type="range"
                              min="10"
                              max="100"
                              step="5"
                              class="memory-slider"
                              value={Math.round(item.importance * 100)}
                              onChange={(e) => {
                                const val = Number(e.currentTarget.value) / 100
                                quickUpdateMutation.mutate({ itemID: item.id, importance: val })
                              }}
                            />
                            <span class="font-mono">{Math.round(item.importance * 100)}%</span>
                            <Button
                              size="small"
                              variant="ghost"
                              onClick={() => weightMutation.mutate({ itemID: item.id, delta: 0.1 })}
                            >
                              +
                            </Button>
                            <Button
                              size="small"
                              variant="ghost"
                              onClick={() => weightMutation.mutate({ itemID: item.id, delta: -0.1 })}
                            >
                              -
                            </Button>
                          </div>

                          <div class="flex flex-wrap items-center gap-1.5">
                            <Button
                              size="small"
                              variant="ghost"
                              onClick={() => quickUpdateMutation.mutate({ itemID: item.id, pinned: !item.pinned })}
                            >
                              <Icon name="pin" size="small" />
                              <span>
                                {item.pinned
                                  ? language.t("settings.memory.action.unpin")
                                  : language.t("settings.memory.action.pin")}
                              </span>
                            </Button>
                            <Button size="small" variant="ghost" onClick={() => openEditorDialog(item)}>
                              {language.t("settings.memory.action.edit")}
                            </Button>
                            <Show
                              when={item.tier === "shadow"}
                              fallback={
                                <Button size="small" variant="ghost" onClick={() => archiveMutation.mutate(item.id)}>
                                  <Icon name="archive" size="small" />
                                  <span>{language.t("settings.memory.action.archive")}</span>
                                </Button>
                              }
                            >
                              <Button size="small" variant="outline" onClick={() => restoreMutation.mutate(item.id)}>
                                {language.t("settings.memory.action.restore")}
                              </Button>
                            </Show>
                            <Button size="small" variant="ghost" onClick={() => deleteMutation.mutate(item.id)}>
                              {language.t("settings.memory.action.delete")}
                            </Button>
                          </div>
                        </div>
                      </div>
                    </div>
                  )
                }}
              </For>
            </div>
          </Show>
        </Show>

        {/* View 2: ECharts Weight Star Map */}
        <Show when={subView() === "map"}>
          <div class="flex flex-col gap-2">
            <div class="text-12-regular text-v2-text-text-muted">{language.t("settings.memory.map.hint")}</div>
            <MemoryWeightMap items={items()} onSelect={(item) => openEditorDialog(item)} />
          </div>
        </Show>

        {/* View 3: Dream Proposals & Run Journal */}
        <Show when={subView() === "dream"}>
          <div class="flex flex-col gap-4">
            <div class="flex flex-col gap-2">
              <div class="text-13-medium text-v2-text-text-base">
                {language.t("settings.memory.dream.proposalsHeading")} ({proposals().length})
              </div>
              <Show
                when={proposals().length > 0}
                fallback={
                  <div class="p-6 text-center text-12-regular text-v2-text-text-muted border border-dashed border-v2-border-border-base rounded-lg">
                    {language.t("settings.memory.dream.noProposals")}
                  </div>
                }
              >
                <div class="memory-list">
                  <For each={proposals()}>
                    {(prop: MemoryProposal) => (
                      <div class="p-3.5 rounded-lg border border-v2-border-border-base bg-v2-background-bg-base flex flex-col gap-2">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                          <div class="flex items-center gap-2">
                            <Badge variant="accent">{prop.action}</Badge>
                            <span class="font-medium text-13-medium text-v2-text-text-base">{prop.title}</span>
                            <Badge variant="neutral">{kindLabel(prop.kind)}</Badge>
                            <Badge variant="neutral">{Math.round(prop.importance * 100)}%</Badge>
                          </div>
                          <div class="flex items-center gap-2">
                            <Button
                              size="small"
                              variant="contrast"
                              disabled={approveProposalMutation.isPending}
                              onClick={() => approveProposalMutation.mutate(prop.id)}
                            >
                              {language.t("settings.memory.proposal.approve")}
                            </Button>
                            <Button
                              size="small"
                              variant="outline"
                              disabled={rejectProposalMutation.isPending}
                              onClick={() => rejectProposalMutation.mutate(prop.id)}
                            >
                              {language.t("settings.memory.proposal.reject")}
                            </Button>
                          </div>
                        </div>
                        <div class="memory-card-content">{prop.content}</div>
                        <Show when={prop.reason}>
                          <div class="text-12-regular text-v2-text-text-muted">
                            {language.t("settings.memory.proposal.reason")}: {prop.reason}
                          </div>
                        </Show>
                      </div>
                    )}
                  </For>
                </div>
              </Show>
            </div>

            <div class="flex flex-col gap-2">
              <div class="text-13-medium text-v2-text-text-base">{language.t("settings.memory.dream.runsHeading")}</div>
              <Show
                when={runs().length > 0}
                fallback={
                  <div class="p-6 text-center text-12-regular text-v2-text-text-muted border border-dashed border-v2-border-border-base rounded-lg">
                    {language.t("settings.memory.dream.noRuns")}
                  </div>
                }
              >
                <div class="memory-list">
                  <For each={runs()}>
                    {(run) => (
                      <div class="p-3 rounded-lg border border-v2-border-border-base bg-v2-background-bg-base flex flex-wrap items-center justify-between gap-2 text-12-regular">
                        <div class="flex flex-wrap items-center gap-2">
                          <Badge variant={run.status === "succeeded" ? "accent" : run.status === "failed" ? "danger" : "neutral"}>
                            {run.status}
                          </Badge>
                          <Badge variant="neutral">{run.trigger}</Badge>
                          <span class="text-v2-text-text-base">{run.summary || run.error || run.phase}</span>
                        </div>
                        <div class="text-v2-text-text-muted font-mono">
                          {formatTime(run.startedAt)} · {run.durationMs}ms
                        </div>
                      </div>
                    )}
                  </For>
                </div>
              </Show>
            </div>
          </div>
        </Show>

        {/* View 4: Memory, Dream & Chinese Embedding Settings */}
        <Show when={subView() === "settings"}>
          <MemoryConfigSection
            server={props.server}
            config={remoteConfig()}
            presets={presets()}
            onSaved={() => void invalidateAll()}
            onRebuild={() => rebuildEmbeddingMutation.mutate()}
            rebuilding={rebuildEmbeddingMutation.isPending}
          />
        </Show>
        </div>
      </div>
    </div>
  )
}

const MemoryConfigSection: Component<{
  server: ServerConnection.Any
  config?: MemoryConfig
  presets: readonly EmbeddingPreset[]
  onSaved: () => void
  onRebuild: () => void
  rebuilding: boolean
}> = (props) => {
  const language = useLanguage()
  const serverCtx = useServerCtx(() => props.server)

  const [enabled, setEnabled] = createSignal(true)
  const [autoRecall, setAutoRecall] = createSignal(true)
  const [coreBudget, setCoreBudget] = createSignal("2000")
  const [dreamEnabled, setDreamEnabled] = createSignal(false)
  const [dreamInterval, setDreamInterval] = createSignal("12")
  const [dreamMinSessions, setDreamMinSessions] = createSignal("3")
  const [dreamMergeMode, setDreamMergeMode] = createSignal<"review" | "auto">("review")
  const [dreamModel, setDreamModel] = createSignal("")
  const [embeddingEnabled, setEmbeddingEnabled] = createSignal(false)
  const [embeddingURL, setEmbeddingURL] = createSignal("")
  const [embeddingAPIKey, setEmbeddingAPIKey] = createSignal("")
  const [embeddingModel, setEmbeddingModel] = createSignal("")
  const [embeddingPrefix, setEmbeddingPrefix] = createSignal("")
  const [embeddingDim, setEmbeddingDim] = createSignal("0")
  const [testing, setTesting] = createSignal(false)
  const [testResult, setTestResult] = createSignal<string>("")

  const providersQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ["memory.dream.providers", ctx ? props.server : "off"] as const,
      queryFn: ctx ? () => ctx.sdk.api.provider.list({}) : skipToken,
    }
  })

  const modelsQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ["memory.dream.models", ctx ? props.server : "off"] as const,
      queryFn: ctx ? () => ctx.sdk.api.model.list({}) : skipToken,
    }
  })

  type DreamModelOption = {
    value: string
    label: string
    meta?: string
  }

  const dreamModelOptions = createMemo<DreamModelOption[]>(() => {
    const providers = providersQuery.isPending ? [] : (providersQuery.data?.data ?? [])
    const models = modelsQuery.isPending ? [] : (modelsQuery.data?.data ?? [])
    const providerMap = new Map(providers.map((p) => [p.id, p]))
    const list: DreamModelOption[] = [
      { value: "", label: language.t("settings.memory.config.dreamModel.auto") },
    ]
    const seen = new Set<string>([""])
    for (const m of models) {
      if (!m.enabled) continue
      const prov = providerMap.get(m.providerID)
      if (prov?.type === "acp") continue
      const ref = `${m.providerID}/${m.modelID}`
      if (seen.has(ref)) continue
      seen.add(ref)
      const pName = prov?.name?.trim() || m.providerID
      const mName = m.name?.trim() || m.modelID
      const meta = m.limit?.context ? `${Math.round(m.limit.context / 1000)}k` : undefined
      list.push({
        value: ref,
        label: `${mName} · ${pName}`,
        meta,
      })
    }
    const current = dreamModel().trim()
    if (current && !seen.has(current)) {
      list.push({ value: current, label: current })
    }
    return list
  })

  let lastSyncedConfig = ""
  createEffect(() => {
    const c = props.config
    if (!c) return
    const serialized = JSON.stringify(c)
    if (serialized === lastSyncedConfig) return
    lastSyncedConfig = serialized
    setEnabled(c.enabled)
    setAutoRecall(c.autoRecall)
    setCoreBudget(String(c.coreTokenBudget || 2000))
    setDreamEnabled(c.dreamEnabled)
    setDreamInterval(String(c.dreamIntervalHours || 12))
    setDreamMinSessions(String(c.dreamMinSessions || 3))
    setDreamMergeMode(c.dreamMergeMode === "auto" ? "auto" : "review")
    setDreamModel(c.dreamModel ?? "")
    setEmbeddingEnabled(c.embeddingEnabled)
    setEmbeddingURL(c.embeddingURL ?? "")
    setEmbeddingAPIKey("")
    setEmbeddingModel(c.embeddingModel ?? "")
    setEmbeddingPrefix(c.embeddingQueryPrefix ?? "")
    setEmbeddingDim(String(c.embeddingDim ?? 0))
  })

  const saveMutation = useMutation(() => ({
    mutationFn: async () => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.memory.config.update({
        enabled: enabled(),
        autoRecall: autoRecall(),
        coreTokenBudget: Number(coreBudget()) || 2000,
        dreamEnabled: dreamEnabled(),
        dreamIntervalHours: Number(dreamInterval()) || 12,
        dreamMinSessions: Number(dreamMinSessions()) || 3,
        dreamMergeMode: dreamMergeMode(),
        dreamModel: dreamModel().trim(),
        embeddingEnabled: embeddingEnabled(),
        embeddingURL: embeddingURL().trim(),
        embeddingAPIKey: embeddingAPIKey().trim() || undefined,
        embeddingModel: embeddingModel().trim(),
        embeddingQueryPrefix: embeddingPrefix(),
        embeddingDim: Number(embeddingDim()) || 0,
      })
    },
    onSuccess: () => {
      props.onSaved()
      showToast({ variant: "success", title: language.t("settings.memory.config.saved") })
    },
    onError: (err) => showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") }),
  }))

  const applyPreset = (preset: EmbeddingPreset) => {
    setEmbeddingEnabled(true)
    setEmbeddingURL(preset.url)
    setEmbeddingModel(preset.model)
    setEmbeddingPrefix(preset.queryPrefix ?? "")
    setEmbeddingDim(String(preset.dim || 0))
  }

  const runTest = async () => {
    const ctx = serverCtx()
    if (!ctx || testing()) return
    setTesting(true)
    setTestResult("")
    try {
      const res = await ctx.sdk.api.memory.embedding.test({
        url: embeddingURL().trim(),
        apiKey: embeddingAPIKey().trim() || undefined,
        model: embeddingModel().trim(),
        queryPrefix: embeddingPrefix(),
        dim: Number(embeddingDim()) || 0,
      })
      if (res.ok) {
        setTestResult(
          language.t("settings.memory.embedding.testOk", { dim: res.dim ?? 0, ms: res.latencyMs ?? 0 }),
        )
      } else {
        setTestResult(res.error || language.t("common.requestFailed"))
      }
    } catch (err) {
      setTestResult(errorMessage(err, ""))
    } finally {
      setTesting(false)
    }
  }

  return (
    <div class="flex flex-col gap-5">
      <div class="flex flex-col gap-1">
        <SettingsRow
          title={language.t("settings.memory.config.enabled.title")}
          description={language.t("settings.memory.config.enabled.description")}
        >
          <Switch checked={enabled()} onChange={setEnabled} />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.autoRecall.title")}
          description={language.t("settings.memory.config.autoRecall.description")}
        >
          <Switch checked={autoRecall()} onChange={setAutoRecall} />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.budget.title")}
          description={language.t("settings.memory.config.budget.description")}
        >
          <input
            type="number"
            class="memory-input !w-28"
            value={coreBudget()}
            onInput={(e) => setCoreBudget(e.currentTarget.value)}
          />
        </SettingsRow>
      </div>

      <div class="flex flex-col gap-1">
        <div class="text-13-medium text-v2-text-text-base mb-1">{language.t("settings.memory.config.dreamSection")}</div>
        <SettingsRow
          title={language.t("settings.memory.config.dreamEnabled.title")}
          description={language.t("settings.memory.config.dreamEnabled.description")}
        >
          <Switch checked={dreamEnabled()} onChange={setDreamEnabled} />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.dreamMergeMode.title")}
          description={language.t("settings.memory.config.dreamMergeMode.description")}
        >
          <Select
            options={[
              { value: "review" as const, label: language.t("settings.memory.config.mergeMode.review") },
              { value: "auto" as const, label: language.t("settings.memory.config.mergeMode.auto") },
            ]}
            current={{
              value: dreamMergeMode(),
              label:
                dreamMergeMode() === "auto"
                  ? language.t("settings.memory.config.mergeMode.auto")
                  : language.t("settings.memory.config.mergeMode.review"),
            }}
            value={(o) => o.value}
            label={(o) => o.label}
            onSelect={(o) => o && setDreamMergeMode(o.value)}
          />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.dreamGate.title")}
          description={language.t("settings.memory.config.dreamGate.description")}
        >
          <div class="flex items-center gap-2">
            <input
              type="number"
              class="memory-input !w-20"
              value={dreamInterval()}
              onInput={(e) => setDreamInterval(e.currentTarget.value)}
            />
            <span class="text-12-regular text-v2-text-text-muted">h /</span>
            <input
              type="number"
              class="memory-input !w-20"
              value={dreamMinSessions()}
              onInput={(e) => setDreamMinSessions(e.currentTarget.value)}
            />
            <span class="text-12-regular text-v2-text-text-muted">{language.t("settings.memory.config.sessionsUnit")}</span>
          </div>
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.dreamModel.title")}
          description={language.t("settings.memory.config.dreamModel.description")}
        >
          <Select<DreamModelOption>
            appearance="base"
            class="w-full sm:w-72"
            options={dreamModelOptions()}
            current={dreamModelOptions().find((o) => o.value === dreamModel().trim()) ?? dreamModelOptions()[0]}
            value={(o) => o.value}
            label={(o) => o.label}
            onSelect={(o) => o && setDreamModel(o.value)}
          >
            {(option) => (
              <div class="flex w-full items-center justify-between gap-3">
                <span class="truncate">{option.label}</span>
                <Show when={option.meta}>
                  {(meta) => <span class="shrink-0 text-11-regular tabular-nums text-v2-text-text-muted">{meta()}</span>}
                </Show>
              </div>
            )}
          </Select>
        </SettingsRow>
      </div>

      <div class="flex flex-col gap-3">
        <div class="text-13-medium text-v2-text-text-base">{language.t("settings.memory.config.embeddingSection")}</div>
        <div class="memory-preset-grid">
          <For each={props.presets}>
            {(preset) => (
              <button
                type="button"
                class="memory-preset-card"
                data-active={embeddingModel() === preset.model && embeddingURL() === preset.url}
                onClick={() => applyPreset(preset)}
              >
                <div class="text-12-medium text-v2-text-text-base">{preset.name}</div>
                <div class="text-11-regular text-v2-text-text-muted">{preset.note}</div>
              </button>
            )}
          </For>
        </div>

        <SettingsRow
          title={language.t("settings.memory.config.embeddingEnabled.title")}
          description={language.t("settings.memory.config.embeddingEnabled.description")}
        >
          <Switch checked={embeddingEnabled()} onChange={setEmbeddingEnabled} />
        </SettingsRow>
        <SettingsRow title={language.t("settings.memory.config.embeddingURL.title")} description="">
          <input
            type="text"
            class="memory-input !w-72"
            placeholder="http://127.0.0.1:11434/v1"
            value={embeddingURL()}
            onInput={(e) => setEmbeddingURL(e.currentTarget.value)}
          />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.embeddingModel.title")}
          description=""
        >
          <input
            type="text"
            class="memory-input !w-72"
            placeholder="bge-m3 / qwen3-embedding"
            value={embeddingModel()}
            onInput={(e) => setEmbeddingModel(e.currentTarget.value)}
          />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.embeddingKey.title")}
          description={
            props.config?.hasEmbeddingAPIKey
              ? language.t("settings.memory.config.embeddingKey.configured")
              : language.t("settings.memory.config.embeddingKey.optional")
          }
        >
          <input
            type="password"
            class="memory-input !w-72"
            placeholder={props.config?.hasEmbeddingAPIKey ? "••••••••" : "sk-..."}
            value={embeddingAPIKey()}
            onInput={(e) => setEmbeddingAPIKey(e.currentTarget.value)}
          />
        </SettingsRow>
        <SettingsRow
          title={language.t("settings.memory.config.embeddingPrefix.title")}
          description={language.t("settings.memory.config.embeddingPrefix.description")}
        >
          <input
            type="text"
            class="memory-input !w-72"
            value={embeddingPrefix()}
            onInput={(e) => setEmbeddingPrefix(e.currentTarget.value)}
          />
        </SettingsRow>

        <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
          <div class="flex flex-wrap items-center gap-2">
            <Button size="small" variant="outline" disabled={testing()} onClick={() => void runTest()}>
              {testing() ? language.t("settings.memory.embedding.testing") : language.t("settings.memory.embedding.test")}
            </Button>
            <Button size="small" variant="outline" disabled={props.rebuilding} onClick={() => props.onRebuild()}>
              {language.t("settings.memory.embedding.rebuild")}
            </Button>
            <Show when={testResult()}>
              <span class="text-12-regular text-v2-text-text-muted">{testResult()}</span>
            </Show>
          </div>
          <Button size="normal" variant="contrast" disabled={saveMutation.isPending} onClick={() => saveMutation.mutate()}>
            {language.t("common.save")}
          </Button>
        </div>
      </div>
    </div>
  )
}

const MemoryEditDialog: Component<{
  item?: MemoryItem
  onSave: (payload: {
    title: string
    content: string
    scope: "global" | "project"
    tier: "core" | "working" | "episodic" | "shadow"
    kind: KindValue
    tags: string[]
    importance: number
    pinned: boolean
  }) => Promise<void>
}> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const initial = untrack(() => props.item)
  const [title, setTitle] = createSignal(initial?.title ?? "")
  const [content, setContent] = createSignal(initial?.content ?? "")
  const [scope, setScope] = createSignal<"global" | "project">(initial?.scope === "project" ? "project" : "global")
  const [tier, setTier] = createSignal<"core" | "working" | "episodic" | "shadow">(
    (initial?.tier as "core" | "working" | "episodic" | "shadow") || "working",
  )
  const [kind, setKind] = createSignal<KindValue>((initial?.kind as KindValue) || "fact")
  const [tagsText, setTagsText] = createSignal((initial?.tags ?? []).join(", "))
  const [importance, setImportance] = createSignal(Math.round((initial?.importance ?? 0.75) * 100))
  const [pinned, setPinned] = createSignal(initial?.pinned ?? false)
  const [saving, setSaving] = createSignal(false)

  const submit = async () => {
    if (!content().trim() || saving()) return
    setSaving(true)
    try {
      const tags = tagsText()
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean)
      await props.onSave({
        title: title().trim(),
        content: content().trim(),
        scope: scope(),
        tier: pinned() ? "core" : tier(),
        kind: kind(),
        tags,
        importance: importance() / 100,
        pinned: pinned(),
      })
    } catch (err) {
      showToast({ variant: "error", title: language.t("common.requestFailed"), description: errorMessage(err, "") })
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitle>
          {props.item ? language.t("settings.memory.dialog.editTitle") : language.t("settings.memory.dialog.newTitle")}
        </DialogTitle>
      </DialogHeader>
      <DialogBody>
        <div class="memory-form-grid">
          <div class="flex flex-col gap-1">
            <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.titleLabel")}</label>
            <input
              type="text"
              class="memory-input"
              value={title()}
              placeholder={language.t("settings.memory.dialog.titlePlaceholder")}
              onInput={(e) => setTitle(e.currentTarget.value)}
            />
          </div>

          <div class="flex flex-col gap-1">
            <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.contentLabel")}</label>
            <textarea
              class="memory-textarea"
              value={content()}
              placeholder={language.t("settings.memory.dialog.contentPlaceholder")}
              onInput={(e) => setContent(e.currentTarget.value)}
            />
          </div>

          <div class="grid grid-cols-3 gap-2">
            <div class="flex flex-col gap-1">
              <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.scopeLabel")}</label>
              <Select
                options={[
                  { value: "global" as const, label: language.t("settings.memory.scope.global") },
                  { value: "project" as const, label: language.t("settings.memory.scope.project") },
                ]}
                current={{
                  value: scope(),
                  label:
                    scope() === "project"
                      ? language.t("settings.memory.scope.project")
                      : language.t("settings.memory.scope.global"),
                }}
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setScope(o.value)}
              />
            </div>

            <div class="flex flex-col gap-1">
              <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.tierLabel")}</label>
              <Select
                options={[
                  { value: "core" as const, label: language.t("settings.memory.tier.core") },
                  { value: "working" as const, label: language.t("settings.memory.tier.working") },
                  { value: "episodic" as const, label: language.t("settings.memory.tier.episodic") },
                ]}
                current={{
                  value: tier() === "shadow" ? "working" : tier(),
                  label:
                    tier() === "core"
                      ? language.t("settings.memory.tier.core")
                      : tier() === "episodic"
                        ? language.t("settings.memory.tier.episodic")
                        : language.t("settings.memory.tier.working"),
                }}
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setTier(o.value)}
              />
            </div>

            <div class="flex flex-col gap-1">
              <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.kindLabel")}</label>
              <Select
                options={[
                  { value: "preference" as const, label: language.t("settings.memory.kind.preference") },
                  { value: "correction" as const, label: language.t("settings.memory.kind.correction") },
                  { value: "decision" as const, label: language.t("settings.memory.kind.decision") },
                  { value: "workflow" as const, label: language.t("settings.memory.kind.workflow") },
                  { value: "fact" as const, label: language.t("settings.memory.kind.fact") },
                ]}
                current={{ value: kind(), label: language.t(`settings.memory.kind.${kind()}`) }}
                value={(o) => o.value}
                label={(o) => o.label}
                onSelect={(o) => o && setKind(o.value)}
              />
            </div>
          </div>

          <div class="flex flex-col gap-1">
            <label class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.dialog.tagsLabel")}</label>
            <input
              type="text"
              class="memory-input"
              value={tagsText()}
              placeholder={language.t("settings.memory.dialog.tagsPlaceholder")}
              onInput={(e) => setTagsText(e.currentTarget.value)}
            />
          </div>

          <div class="flex items-center justify-between gap-4">
            <div class="flex items-center gap-2">
              <span class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.weight.importance")}</span>
              <input
                type="range"
                min="10"
                max="100"
                step="5"
                class="memory-slider !w-36"
                value={importance()}
                onInput={(e) => setImportance(Number(e.currentTarget.value))}
              />
              <span class="text-12-regular font-mono">{importance()}%</span>
            </div>
            <div class="flex items-center gap-2">
              <span class="text-12-medium text-v2-text-text-muted">{language.t("settings.memory.action.pin")}</span>
              <Switch checked={pinned()} onChange={setPinned} />
            </div>
          </div>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button variant="contrast" disabled={saving() || !content().trim()} onClick={() => void submit()}>
          {language.t("common.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
