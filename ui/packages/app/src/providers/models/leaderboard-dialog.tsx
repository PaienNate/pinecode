import { useQuery } from "@tanstack/solid-query"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Icon } from "@opencode/ui/icon"
import { Loader } from "@opencode/ui/loader"
import { TextInput } from "@opencode/ui/text-input"
import { createMemo, createSignal, For, Show, type Component } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useModels } from "@/providers/models/models"
import { BaselineChip, IntelligenceMeter, normalizeMatchName } from "./intelligence-meter"

type OwnedMatch = {
  providerName: string
  planLabel?: string
  eligible: boolean
}

export const DialogModelLeaderboard: Component = () => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const models = useModels()

  const [query, setQuery] = createSignal("")
  const [ownedOnly, setOwnedOnly] = createSignal(false)

  const leaderboardQuery = useQuery(() => ({
    queryKey: ["model.benchmarks.list", serverSdk.scope] as const,
    queryFn: () => serverSdk.api.model.benchmarks.list(),
    staleTime: 60_000,
  }))

  // Map normalized model keys/names from connected providers so the global
  // leaderboard highlights models the user already has access to.
  const ownedByKey = createMemo(() => {
    const map = new Map<string, OwnedMatch[]>()
    const add = (key: string, match: OwnedMatch) => {
      if (!key) return
      const existing = map.get(key)
      if (!existing) {
        map.set(key, [match])
        return
      }
      if (!existing.some((item) => item.providerName === match.providerName)) {
        existing.push(match)
      }
    }
    for (const item of models.list()) {
      const eligible = item.plan?.eligible !== false
      const planLabel = item.plan
        ? item.plan.free
          ? language.t("model.plan.free")
          : item.plan.eligible && item.plan.monthlyCredits
            ? language.t("model.plan.credits", { plan: item.plan.plan, credits: item.plan.monthlyCredits })
            : item.plan.eligible
              ? item.plan.plan
              : language.t("model.plan.ineligible")
        : undefined
      const match: OwnedMatch = {
        providerName: item.provider.name,
        planLabel,
        eligible,
      }
      const rawID = item.api?.id ?? item.id
      add(normalizeMatchName(rawID), match)
      add(normalizeMatchName(item.name), match)
      const stripped = normalizeMatchName(rawID).replace(/-(uncensored|latest|contributor|preview|paid|experimental)$/, "")
      if (stripped) add(stripped, match)
    }
    return map
  })

  const allEntries = createMemo(() => (leaderboardQuery.isPending ? [] : (leaderboardQuery.data?.data ?? [])))

  const matchesFor = (key: string, name: string): OwnedMatch[] => {
    const map = ownedByKey()
    return map.get(normalizeMatchName(key)) ?? map.get(normalizeMatchName(name)) ?? []
  }

  const ownedCount = createMemo(() =>
    allEntries().filter((entry) => matchesFor(entry.key, entry.name).some((m) => m.eligible)).length,
  )

  const filteredEntries = createMemo(() => {
    const needle = query().trim().toLowerCase()
    const onlyOwned = ownedOnly()
    return allEntries().filter((entry) => {
      if (onlyOwned && !matchesFor(entry.key, entry.name).some((m) => m.eligible)) return false
      if (!needle) return true
      const hay = `${entry.name} ${entry.key} ${entry.summary ?? ""}`.toLowerCase()
      return hay.includes(needle)
    })
  })

  return (
    <Dialog size="large" variant="settings" class="settings-manage-models-dialog">
      <DialogHeader closeLabel={language.t("common.close")}>
        <DialogTitleGroup
          title={language.t("model.leaderboard.title")}
          description={language.t("model.leaderboard.description")}
        />
      </DialogHeader>
      <DialogBody class="flex min-h-0 flex-1 flex-col gap-3">
        <div class="flex flex-col gap-2">
          <TextInput
            type="search"
            appearance="base"
            class="!h-8 !w-full"
            leadingIcon={<Icon name="magnifying-glass" />}
            value={query()}
            onInput={(event) => setQuery(event.currentTarget.value)}
            placeholder={language.t("model.leaderboard.searchPlaceholder")}
            spellcheck={false}
            autocomplete="off"
            autofocus
            showClearButton={!!query()}
            clearIcon="close"
            clearLabel={language.t("common.clear")}
            onClearClick={() => setQuery("")}
          />
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <Button
                size="small"
                variant={!ownedOnly() ? "contrast" : "ghost-muted"}
                onClick={() => setOwnedOnly(false)}
              >
                {language.t("model.leaderboard.filterAll", { count: allEntries().length })}
              </Button>
              <Button
                size="small"
                variant={ownedOnly() ? "contrast" : "ghost-muted"}
                onClick={() => setOwnedOnly(true)}
              >
                {language.t("model.leaderboard.filterOwned", { count: ownedCount() })}
              </Button>
            </div>
            <BaselineChip />
          </div>
        </div>

        <div
          class="min-h-0 flex-1 overflow-y-auto rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01"
          data-scrollable
        >
          <Show
            when={!leaderboardQuery.isPending}
            fallback={
              <div class="flex items-center justify-center gap-2 py-10 text-12-regular text-v2-text-text-muted">
                <Loader />
                <span>
                  {language.t("common.loading")}
                  {language.t("common.loading.ellipsis")}
                </span>
              </div>
            }
          >
            <Show
              when={filteredEntries().length > 0}
              fallback={
                <div class="py-10 text-center text-12-regular text-v2-text-text-muted">
                  {language.t("model.leaderboard.empty")}
                </div>
              }
            >
              <div class="divide-y divide-v2-border-border-muted">
                <For each={filteredEntries()}>
                  {(entry) => {
                    const owned = () => matchesFor(entry.key, entry.name)
                    return (
                      <div class="flex items-center gap-2.5 px-3 py-2 hover:bg-v2-overlay-simple-overlay-hover">
                        <span class="w-7 shrink-0 text-right font-mono text-11-medium text-v2-text-text-faint tabular-nums">
                          #{entry.rank}
                        </span>
                        <IntelligenceMeter
                          score={entry.intelligence}
                          modelKey={`leaderboard:${entry.key}`}
                          modelName={entry.name}
                          calibratable
                        />
                        <div class="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div class="flex min-w-0 items-center gap-1.5">
                            <span class="truncate text-13-medium text-v2-text-text-strong">{entry.name}</span>
                            <Show when={entry.coding}>
                              {(code) => (
                                <span class="shrink-0 rounded bg-v2-overlay-simple-overlay-hover px-1.5 py-0.5 font-mono text-[10px] text-v2-text-text-muted tabular-nums">
                                  {language.t("model.benchmark.codingLabel")} {code().toFixed(1)}
                                </span>
                              )}
                            </Show>
                          </div>
                          <Show when={entry.summary}>
                            {(desc) => (
                              <span class="truncate text-11-regular text-v2-text-text-faint" title={desc()}>
                                {desc()}
                              </span>
                            )}
                          </Show>
                        </div>
                        <Show when={owned().length > 0}>
                          <div class="flex shrink-0 flex-wrap items-center justify-end gap-1">
                            <For each={owned().slice(0, 2)}>
                              {(match) => (
                                <span
                                  class="inline-flex items-center rounded px-1.5 py-0.5 text-[11px] leading-none"
                                  classList={{
                                    "bg-emerald-500/12 text-emerald-600 dark:text-emerald-400": match.eligible,
                                    "bg-v2-overlay-simple-overlay-hover text-v2-text-text-faint": !match.eligible,
                                  }}
                                  title={match.planLabel ? `${match.providerName} · ${match.planLabel}` : match.providerName}
                                >
                                  {match.providerName}
                                  <Show when={match.planLabel}>{(lbl) => ` · ${lbl()}`}</Show>
                                </span>
                              )}
                            </For>
                          </div>
                        </Show>
                      </div>
                    )
                  }}
                </For>
              </div>
            </Show>
          </Show>
        </div>
      </DialogBody>
    </Dialog>
  )
}
