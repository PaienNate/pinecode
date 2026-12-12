import { createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import { skipToken, useQuery } from "@tanstack/solid-query"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Loader } from "@opencode/ui/loader"
import { useLanguage } from "@/runtime/i18n/language"
import { usePlatform } from "@/runtime/platform/platform"
import { useSettingsDialog } from "@/settings/command"
import type { ServerSDK } from "@/runtime/server/client"
import type { ProviderBalance, ProviderBalanceAmount, ProviderBalanceWindow } from "@opencode/client/heyapi"
import { useNavigate } from "@solidjs/router"
import type { ServerConnection } from "@/runtime/server/registry"
import { sessionHref } from "@/shell/routes/session"
import { UsageOverview } from "./overview"
import { createBalanceController } from "./controller"
import "./dialog.css"

const amountLabel = (entry: ProviderBalanceAmount, locale: string) => {
  const number = Number(entry.remaining)
  if (!Number.isFinite(number)) return `${entry.remaining} ${entry.unit}`
  if (entry.unit === "CNY" || entry.unit === "USD")
    return new Intl.NumberFormat(locale, { style: "currency", currency: entry.unit, maximumFractionDigits: 8 }).format(number)
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 8 }).format(number)} ${entry.unit}`
}

export function BalanceDialog(props: {
  sdk: () => ServerSDK | undefined
  name: string
  serverKey?: ServerConnection.Key
  overview?: boolean
}) {
  const language = useLanguage()
  const platform = usePlatform()
  const navigate = useNavigate()
  const openSettings = useSettingsDialog("providers")
  const controller = createBalanceController(props.sdk, platform.fetch)
  const state = controller.state
  const openSession = (sessionID: string) => {
    if (!props.serverKey) return
    navigate(sessionHref(props.serverKey, sessionID))
  }

  const [tab, setTab] = createSignal<"balances" | "statistics">(props.overview ? "statistics" : "balances")
  const [now, setNow] = createSignal(Date.now())
  const nowTimer = setInterval(() => setNow(Date.now()), 1_000)
  onCleanup(() => clearInterval(nowTimer))

  const browserTz = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"
  const todaySpend = useQuery(() => {
    const sdk = props.sdk()
    return {
      queryKey: sdk
        ? sdk.api.statistics.today.queryKey({ timezone: browserTz })
        : (["statistics.today", "disconnected", browserTz] as const),
      queryFn: sdk
        ? ({ signal }: { signal: AbortSignal }) =>
            sdk.api.statistics
              .today({ timezone: browserTz }, { signal: AbortSignal.any([signal, AbortSignal.timeout(10_000)]) })
              .catch(() => undefined)
        : skipToken,
      retry: false,
      refetchOnMount: "always" as const,
    }
  })

  const todaySpendData = () => (todaySpend.isPending ? undefined : todaySpend.data)

  const todayByProvider = createMemo(() => {
    const map = new Map<string, { costUsd: number; calls: number; tokens: number }>()
    for (const item of todaySpendData()?.byProvider ?? []) {
      map.set(item.provider.trim().toLowerCase(), item)
    }
    return map
  })

  const usdFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { style: "currency", currency: "USD", maximumFractionDigits: 4 }),
  )
  const compactFmt = createMemo(
    () => new Intl.NumberFormat(language.intl(), { notation: "compact", maximumFractionDigits: 1 }),
  )
  const formatUsd = (v: number) => usdFmt().format(v)

  const time = (value?: string) =>
    value && !Number.isNaN(Date.parse(value))
      ? new Intl.DateTimeFormat(language.intl(), { dateStyle: "medium", timeStyle: "short" }).format(new Date(value))
      : language.t("balance.unknown")
  const status = (row: ProviderBalance) =>
    row.error
      ? language.t(`balance.error.${row.error}` as "balance.error.unavailable")
      : language.t(`balance.state.${row.state}` as "balance.state.ready")
  const windowTitle = (entry: ProviderBalanceWindow) => {
    const win = language.t(`balance.window.${entry.window}`)
    const label = entry.label?.trim()
    if (!label || label === "TOKENS_LIMIT" || label === "CREDIT_LIMIT") return win
    return `${label} · ${win}`
  }

  const cooldownSeconds = (row: ProviderBalance) => {
    if (!row.nextRefreshAt) return 0
    const ms = Date.parse(row.nextRefreshAt) - now()
    if (!Number.isFinite(ms) || ms <= 0) return 0
    return Math.ceil(ms / 1000)
  }
  const isRowPending = (providerID: string) => state().pending.includes(providerID)
  const refreshableIds = createMemo(() =>
    state()
      .rows.filter(
        (row) => row.state !== "disabled" && !isRowPending(row.providerID) && cooldownSeconds(row) <= 0,
      )
      .map((row) => row.providerID),
  )
  const minAllCooldown = createMemo(() => {
    let min = Infinity
    for (const row of state().rows) {
      if (row.state === "disabled" || isRowPending(row.providerID)) continue
      const sec = cooldownSeconds(row)
      if (sec > 0 && sec < min) min = sec
    }
    return Number.isFinite(min) ? min : 0
  })

  return (
    <Dialog size="x-large" containerClass="pine-balance-dialog-container">
      <DialogHeader>
        <div class="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-2.5 pr-2 sm:gap-3">
          <DialogTitleGroup
            title={language.t(tab() === "statistics" ? "balance.tab.statistics" : "balance.tab.balances")}
            description={`${props.name} · ${language.t("balance.dialogDescription")}`}
          />
          <div
            class="inline-flex shrink-0 items-center rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-0.5"
            role="tablist"
            data-testid="balance-dialog-tabs"
          >
            <button
              type="button"
              role="tab"
              aria-selected={tab() === "balances"}
              data-testid="balance-tab-balances"
              class="rounded-md px-3 py-1 text-12-medium transition-colors"
              classList={{
                "bg-v2-background-bg-base text-v2-text-text-strong shadow-xs": tab() === "balances",
                "text-v2-text-text-muted hover:text-v2-text-text-base": tab() !== "balances",
              }}
              onClick={() => setTab("balances")}
            >
              {language.t("balance.tab.balances")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab() === "statistics"}
              data-testid="balance-tab-statistics"
              class="rounded-md px-3 py-1 text-12-medium transition-colors"
              classList={{
                "bg-v2-background-bg-base text-v2-text-text-strong shadow-xs": tab() === "statistics",
                "text-v2-text-text-muted hover:text-v2-text-text-base": tab() !== "statistics",
              }}
              onClick={() => setTab("statistics")}
            >
              {language.t("balance.tab.statistics")}
            </button>
          </div>
        </div>
      </DialogHeader>

      <DialogBody>
        <div class="pine-balance-scroll" data-scrollable>
          <Show
            when={tab() === "balances"}
            fallback={
              <Show when={props.sdk()} keyed>
                {(sdk) => <UsageOverview sdk={sdk} onOpenSession={props.serverKey ? openSession : undefined} />}
              </Show>
            }
          >
          <Show when={todaySpendData()}>
            {(today) => (
              <section
                class="mb-3.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5"
                data-testid="balance-today-spend"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex flex-col gap-0.5">
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("balance.todaySpend.title")} · {today().date}
                    </span>
                    <div class="flex flex-wrap items-baseline gap-2.5">
                      <span class="text-20-medium tabular-nums text-v2-text-text-strong">
                        {formatUsd(today().costUsd)}
                      </span>
                      <span class="text-12-regular tabular-nums text-v2-text-text-muted">
                        {language.t("balance.todaySpend.summary", {
                          calls: today().calls,
                          tokens: compactFmt().format(today().totalTokens),
                        })}
                        <Show when={today().cacheHitRate > 0}>
                          {" · "}
                          {language.t("usage.recorded.cacheHit", { percent: Math.round(today().cacheHitRate) })}
                        </Show>
                      </span>
                    </div>
                  </div>
                  <Button size="small" variant="outline" onClick={() => setTab("statistics")}>
                    {language.t("balance.todaySpend.viewDetails")}
                  </Button>
                </div>
                <Show when={today().byProvider.length > 0}>
                  <div class="mt-2.5 flex flex-wrap gap-1.5 border-t-[0.5px] border-v2-border-border-muted pt-2.5">
                    <For each={today().byProvider}>
                      {(item) => (
                        <div class="inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 py-1 text-11-regular tabular-nums">
                          <span class="font-medium text-v2-text-text-base">{item.provider}</span>
                          <span class="text-v2-text-text-strong">{formatUsd(item.costUsd)}</span>
                          <span class="text-v2-text-text-faint">({item.calls})</span>
                        </div>
                      )}
                    </For>
                  </div>
                </Show>
              </section>
            )}
          </Show>

          <Show when={state().phase === "loading"}>
            <div class="flex justify-center py-5">
              <Loader />
            </div>
          </Show>
          <Show when={state().phase === "failed"}>
            <div
              role="alert"
              class="mb-3 flex items-center justify-between gap-2 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
            >
              <span>{language.t("balance.failed")}</span>
              <Button size="small" variant="outline" onClick={controller.retry}>
                {language.t("usage.retry")}
              </Button>
            </div>
          </Show>
          <Show when={state().phase === "ready" && state().rows.length === 0}>
            <p class="m-0 py-3 text-12-regular text-v2-text-text-muted">{language.t("balance.empty")}</p>
          </Show>
          <div class="flex flex-col gap-3">
            <For each={state().rows}>
              {(row) => {
                const pending = () => isRowPending(row.providerID)
                const cooldown = () => cooldownSeconds(row)
                return (
                <section
                  class="pine-balance-card rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-3.5"
                  data-refreshing={pending() ? "true" : undefined}
                  aria-label={row.name}
                  aria-busy={pending() ? "true" : undefined}
                >
                  <div class="flex flex-wrap items-center justify-between gap-2.5 sm:gap-3">
                    <div class="min-w-0 flex-1">
                      <div class="flex flex-wrap items-center gap-2">
                        <h3 class="m-0 truncate text-14-medium text-v2-text-text-strong">{row.name}</h3>
                        <Show when={todayByProvider().get(row.name.trim().toLowerCase())}>
                          {(spend) => (
                            <Badge variant="subtle">
                              {language.t("balance.todaySpend.providerBadge", {
                                cost: formatUsd(spend().costUsd),
                                calls: spend().calls,
                              })}
                            </Badge>
                          )}
                        </Show>
                      </div>
                      <span class="text-12-regular text-v2-text-text-muted">{row.plan || row.adapter}</span>
                    </div>
                    <Button
                      size="small"
                      variant="outline"
                      class="shrink-0 tabular-nums"
                      disabled={pending() || row.state === "disabled" || cooldown() > 0}
                      onClick={() => controller.refresh([row.providerID])}
                    >
                      <Show
                        when={pending()}
                        fallback={
                          cooldown() > 0
                            ? language.t("balance.refreshCooldown", { seconds: cooldown() })
                            : language.t("balance.refresh")
                        }
                      >
                        <span class="inline-flex items-center gap-1.5">
                          <span class="pine-balance-spinner" aria-hidden="true" />
                          <span>{language.t("balance.refreshing")}</span>
                        </span>
                      </Show>
                    </Button>
                  </div>
                  <p
                    class="my-1.5 flex flex-wrap items-center gap-1.5 text-12-regular"
                    classList={{
                      "text-v2-state-fg-danger": !pending() && Boolean(row.error),
                      "text-v2-text-text-muted": pending() || !row.error,
                    }}
                    role={!pending() && row.error ? "alert" : undefined}
                  >
                    <Show
                      when={pending()}
                      fallback={
                        <>
                          <span>{status(row)}</span>
                          <Show when={row.state === "stale" && row.lastSuccessAt}>
                            <span>· {language.t("balance.lastSuccess", { time: time(row.lastSuccessAt) })}</span>
                          </Show>
                        </>
                      }
                    >
                      <span class="pine-balance-spinner" aria-hidden="true" />
                      <span>{language.t("balance.refreshingDetail")}</span>
                    </Show>
                  </p>
                  <Show when={row.available === false}>
                    <p class="m-0 text-12-regular text-v2-state-fg-warning">{language.t("balance.unavailableAccount")}</p>
                  </Show>
                  <For each={row.entries}>
                    {(entry) => (
                      <div class="mt-2 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2 text-13-regular tabular-nums">
                        <Show
                          when={entry.kind === "balance"}
                          fallback={
                            <>
                              <div class="flex flex-wrap items-baseline justify-between gap-1.5 sm:gap-2">
                                <span>{windowTitle(entry as ProviderBalanceWindow)}</span>
                                <span>
                                  {language.t("balance.percent", {
                                    used: (entry as ProviderBalanceWindow).usedPercent.toFixed(1),
                                    left: (entry as ProviderBalanceWindow).remainingPercent.toFixed(1),
                                  })}
                                </span>
                              </div>
                              <div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-v2-background-bg-base">
                                <div
                                  class="h-full rounded-full bg-v2-text-text-accent"
                                  style={{ width: `${Math.min(100, (entry as ProviderBalanceWindow).usedPercent)}%` }}
                                />
                              </div>
                              <Show when={(entry as ProviderBalanceWindow).resetsAt}>
                                <p class="m-0 mt-1 text-11-regular text-v2-text-text-muted">
                                  {language.t("balance.resets", { time: time((entry as ProviderBalanceWindow).resetsAt) })}
                                </p>
                              </Show>
                            </>
                          }
                        >
                          <div class="flex flex-wrap items-baseline justify-between gap-1.5 sm:gap-2">
                            <span class="text-v2-text-text-muted">{language.t("balance.remaining")}</span>
                            <strong class="font-medium text-v2-text-text-strong">
                              {amountLabel(entry as ProviderBalanceAmount, language.intl())}
                            </strong>
                          </div>
                        </Show>
                      </div>
                    )}
                  </For>
                  <Show when={row.warnings.length}>
                    <p class="m-0 mt-1.5 text-12-regular text-v2-state-fg-warning">{language.t("balance.warning")}</p>
                  </Show>
                  <Show when={!pending() && cooldown() > 0 && row.nextRefreshAt}>
                    <p class="m-0 mt-1 text-11-regular text-v2-text-text-muted">
                      {language.t("balance.wait", { time: time(row.nextRefreshAt) })}
                    </p>
                  </Show>
                </section>
                )
              }}
            </For>
          </div>
        </Show>
        </div>
      </DialogBody>

      <Show when={tab() === "balances"}>
        <DialogFooter>
          <Button variant="outline" onClick={() => openSettings()}>
            {language.t("balance.configure")}
          </Button>
          <Button
            variant="neutral"
            class="tabular-nums"
            disabled={state().phase !== "ready" || refreshableIds().length === 0}
            onClick={() => controller.refresh(refreshableIds())}
          >
            <Show
              when={state().pending.length > 0 && refreshableIds().length === 0}
              fallback={
                refreshableIds().length === 0 && minAllCooldown() > 0
                  ? language.t("balance.refreshAllCooldown", { seconds: minAllCooldown() })
                  : language.t("balance.refreshAll")
              }
            >
              <span class="inline-flex items-center gap-1.5">
                <span class="pine-balance-spinner" aria-hidden="true" />
                <span>{language.t("balance.refreshingAll")}</span>
              </span>
            </Show>
          </Button>
        </DialogFooter>
      </Show>
    </Dialog>
  )
}
