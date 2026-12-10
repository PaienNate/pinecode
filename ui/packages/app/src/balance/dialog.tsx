import { For, Show } from "solid-js"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Loader } from "@opencode/ui/loader"
import { useLanguage } from "@/runtime/i18n/language"
import { usePlatform } from "@/runtime/platform/platform"
import { useSettingsDialog } from "@/settings/command"
import type { ServerSDK } from "@/runtime/server/client"
import type { ProviderBalance, ProviderBalanceAmount, ProviderBalanceWindow } from "@opencode/client/heyapi"
import { UsageOverview } from "./overview"
import { createBalanceController } from "./controller"

const amountLabel = (entry: ProviderBalanceAmount, locale: string) => {
  const number = Number(entry.remaining)
  if (!Number.isFinite(number)) return `${entry.remaining} ${entry.unit}`
  if (entry.unit === "CNY" || entry.unit === "USD")
    return new Intl.NumberFormat(locale, { style: "currency", currency: entry.unit, maximumFractionDigits: 8 }).format(number)
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 8 }).format(number)} ${entry.unit}`
}

export function BalanceDialog(props: { sdk: () => ServerSDK | undefined; name: string; overview?: boolean }) {
  const language = useLanguage()
  const platform = usePlatform()
  const openSettings = useSettingsDialog("providers")
  const controller = createBalanceController(props.sdk, platform.fetch)
  const state = controller.state
  const time = (value?: string) =>
    value && !Number.isNaN(Date.parse(value))
      ? new Intl.DateTimeFormat(language.intl(), { dateStyle: "medium", timeStyle: "short" }).format(new Date(value))
      : language.t("balance.unknown")
  const status = (row: ProviderBalance) =>
    row.error
      ? language.t(`balance.error.${row.error}` as "balance.error.unavailable")
      : language.t(`balance.state.${row.state}` as "balance.state.ready")
  const windowTitle = (entry: ProviderBalanceWindow) => language.t(`balance.window.${entry.window}`)

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t(props.overview ? "usage.recorded.title" : "balance.title")}
          description={`${props.name} · ${language.t("balance.description")}`}
        />
      </DialogHeader>
      <DialogBody class="max-h-[70vh] min-h-[180px] overflow-y-auto px-4 pb-4" data-scrollable>
        <Show when={props.overview && props.sdk()} keyed>
          {(sdk) => <UsageOverview sdk={sdk} />}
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
            {(row) => (
              <section
                class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-3.5"
                aria-label={row.name}
              >
                <div class="flex items-center justify-between gap-3">
                  <div class="min-w-0">
                    <h3 class="m-0 truncate text-14-medium text-v2-text-text-strong">{row.name}</h3>
                    <span class="text-12-regular text-v2-text-text-muted">{row.plan || row.adapter}</span>
                  </div>
                  <Button
                    size="small"
                    variant="outline"
                    disabled={
                      state().pending.includes(row.providerID) ||
                      row.state === "disabled" ||
                      (!!row.nextRefreshAt && Date.parse(row.nextRefreshAt) > Date.now())
                    }
                    onClick={() => controller.refresh([row.providerID])}
                  >
                    {language.t("balance.refresh")}
                  </Button>
                </div>
                <p
                  class="my-1.5 text-12-regular"
                  classList={{
                    "text-v2-state-fg-danger": Boolean(row.error),
                    "text-v2-text-text-muted": !row.error,
                  }}
                  role={row.error ? "alert" : undefined}
                >
                  {status(row)}
                  <Show when={row.state === "stale" && row.lastSuccessAt}>
                    {" "}
                    · {language.t("balance.lastSuccess", { time: time(row.lastSuccessAt) })}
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
                            <div class="flex justify-between gap-2">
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
                            <p class="m-0 mt-1 text-11-regular text-v2-text-text-muted">
                              {language.t("balance.resets", { time: time((entry as ProviderBalanceWindow).resetsAt) })}
                            </p>
                          </>
                        }
                      >
                        <div class="flex justify-between gap-2">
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
                <Show when={row.nextRefreshAt && Date.parse(row.nextRefreshAt) > Date.now()}>
                  <p class="m-0 mt-1 text-11-regular text-v2-text-text-muted">
                    {language.t("balance.wait", { time: time(row.nextRefreshAt) })}
                  </p>
                </Show>
              </section>
            )}
          </For>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" onClick={() => openSettings()}>
          {language.t("balance.configure")}
        </Button>
        <Button
          variant="neutral"
          disabled={state().phase !== "ready" || !state().rows.length}
          onClick={() => controller.refresh(state().rows.map((row) => row.providerID))}
        >
          {language.t("balance.refreshAll")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
