import { For, Show, untrack } from "solid-js"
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
  const controller = createBalanceController(untrack(() => props.sdk), platform.fetch)
  const state = controller.state
  const time = (value?: string) => value && !Number.isNaN(Date.parse(value)) ? new Intl.DateTimeFormat(language.intl(), { dateStyle: "medium", timeStyle: "short" }).format(new Date(value)) : language.t("balance.unknown")
  const status = (row: ProviderBalance) => row.error ? language.t(`balance.error.${row.error}` as "balance.error.unavailable") : language.t(`balance.state.${row.state}` as "balance.state.ready")
  const windowTitle = (entry: ProviderBalanceWindow) => language.t(`balance.window.${entry.window}`)

  return <Dialog size="large" fit>
    <DialogHeader><DialogTitleGroup title={language.t(props.overview ? "usage.recorded.title" : "balance.title")} description={`${props.name} · ${language.t("balance.description")}`} /></DialogHeader>
    <DialogBody class="max-h-[70vh] min-h-[180px] overflow-y-auto px-4 pb-4" data-scrollable>
      <Show when={props.overview && props.sdk()} keyed>{(sdk) => <UsageOverview sdk={sdk} />}</Show>
      <Show when={state().phase === "loading"}><div class="flex justify-center py-5"><Loader /></div></Show>
      <Show when={state().phase === "failed"}><p role="alert">{language.t("balance.failed")} <Button variant="outline" onClick={controller.retry}>{language.t("usage.retry")}</Button></p></Show>
      <Show when={state().phase === "ready" && state().rows.length === 0}><p>{language.t("balance.empty")}</p></Show>
      <div class="flex flex-col gap-3">
        <For each={state().rows}>{(row) => <section class="rounded-md border border-v2-border-border-base p-3" aria-label={row.name}>
          <div class="flex items-center justify-between gap-3"><div class="min-w-0"><h3 class="m-0 truncate text-[14px] leading-5">{row.name}</h3><span class="text-[12px] text-v2-text-text-muted">{row.plan || row.adapter}</span></div>
            <Button variant="outline" disabled={state().pending.includes(row.providerID) || row.state === "disabled" || !!row.nextRefreshAt && Date.parse(row.nextRefreshAt) > Date.now()} onClick={() => controller.refresh([row.providerID])}>{language.t("balance.refresh")}</Button>
          </div>
          <p class="my-1 text-[12px] text-v2-text-text-muted" role={row.error ? "alert" : undefined}>{status(row)}<Show when={row.state === "stale" && row.lastSuccessAt}> · {language.t("balance.lastSuccess", { time: time(row.lastSuccessAt) })}</Show></p>
          <Show when={row.available === false}><p class="text-[12px]">{language.t("balance.unavailableAccount")}</p></Show>
          <For each={row.entries}>{(entry) => <div class="mt-2 rounded bg-v2-background-bg-muted px-3 py-2 text-[13px] leading-5 tabular-nums">
            <Show when={entry.kind === "balance"} fallback={<>
              <div class="flex justify-between"><span>{windowTitle(entry as ProviderBalanceWindow)}</span><span>{language.t("balance.percent", { used: (entry as ProviderBalanceWindow).usedPercent.toFixed(1), left: (entry as ProviderBalanceWindow).remainingPercent.toFixed(1) })}</span></div>
              <div class="mt-1 h-1.5 rounded bg-v2-background-bg-base"><div class="h-full rounded bg-v2-text-text-accent" style={{ width: `${Math.min(100, (entry as ProviderBalanceWindow).usedPercent)}%` }} /></div>
              <p class="m-0 text-[12px] text-v2-text-text-muted">{language.t("balance.resets", { time: time((entry as ProviderBalanceWindow).resetsAt) })}</p>
            </>}>
              <div class="flex justify-between"><span>{language.t("balance.remaining")}</span><strong>{amountLabel(entry as ProviderBalanceAmount, language.intl())}</strong></div>
            </Show>
          </div>}</For>
          <Show when={row.warnings.length}><p class="text-[12px] text-v2-text-text-muted">{language.t("balance.warning")}</p></Show>
          <Show when={row.nextRefreshAt && Date.parse(row.nextRefreshAt) > Date.now()}><p class="text-[12px] text-v2-text-text-muted">{language.t("balance.wait", { time: time(row.nextRefreshAt) })}</p></Show>
        </section>}</For>
      </div>
    </DialogBody>
    <DialogFooter><Button variant="outline" onClick={() => openSettings()}>{language.t("balance.configure")}</Button><Button variant="neutral" disabled={state().phase !== "ready" || !state().rows.length} onClick={() => controller.refresh(state().rows.map((row) => row.providerID))}>{language.t("balance.refreshAll")}</Button></DialogFooter>
  </Dialog>
}
