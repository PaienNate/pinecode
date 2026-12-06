import { createResource, createSignal, For, Show, onCleanup } from "solid-js"
import { Button } from "@opencode/ui/button"
import { Loader } from "@opencode/ui/loader"
import { useLanguage } from "@/runtime/i18n/language"
import type { ServerSDK } from "@/runtime/server/client"

export function UsageOverview(props: { sdk: ServerSDK }) {
  const language = useLanguage()
  const [period, setPeriod] = createSignal<{ from?: string; to?: string }>({})
  const abort = new AbortController()
  onCleanup(() => abort.abort())
  const [report, { refetch }] = createResource(period, (filter) =>
    props.sdk.api.statistics.report({ ...filter, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone }, {
      signal: AbortSignal.any([abort.signal, AbortSignal.timeout(15_000)]),
    }),
  )
  const number = (value: number | null | undefined) =>
    value == null ? language.t("balance.unknown") : new Intl.NumberFormat(language.intl()).format(value)
  const costs = (value: number | null) => value == null ? language.t("balance.unknown") :
    new Intl.NumberFormat(language.intl(), { currency: "USD", style: "currency" }).format(value)
  return <section class="mb-4 rounded-md border border-v2-border-border-base p-3">
    <h3 class="mb-2">{language.t("usage.recorded.title")}</h3>
    <form class="flex flex-wrap items-end gap-2" onSubmit={(event) => {
      event.preventDefault()
      const form = new FormData(event.currentTarget)
      // A date input always carries text; a File would mean the form was tampered with.
      const field = (name: string) => {
        const value = form.get(name)
        return typeof value === "string" ? value : ""
      }
      setPeriod({ from: field("from") || undefined, to: field("to") || undefined })
    }}>
      <label class="flex flex-col">{language.t("usage.recorded.from")}<input name="from" type="date" /></label>
      <label class="flex flex-col">{language.t("usage.recorded.to")}<input name="to" type="date" /></label>
      <Button type="submit" variant="outline" disabled={report.loading}>{language.t("usage.recorded.apply")}</Button>
    </form>
    <Show when={report.loading}><Loader /></Show>
    <Show when={!!report.error}><p role="alert">{language.t("usage.recorded.failed")} <Button variant="outline" onClick={() => void refetch()}>{language.t("usage.retry")}</Button></p></Show>
    <Show when={(report.state === "ready" || report.state === "refreshing") && report.latest}>{(view) => <>
      <dl class="mt-2 grid grid-cols-2 gap-2 tabular-nums">
        <dt>{language.t("usage.recorded.requests")}</dt><dd>{number(view().totals.requests)}</dd>
        <dt>{language.t("usage.recorded.tokens")}</dt><dd>{number(view().totals.totalTokens)}</dd>
        <dt>{language.t("usage.recorded.estimate")}</dt><dd>{costs(view().totals.costUsd)}</dd>
      </dl>
      <For each={[
        { label: language.t("usage.recorded.providers"), entries: view().providers.map((x) => [x.name, x.tokens] as const) },
        { label: language.t("usage.recorded.models"), entries: view().models.map((x) => [x.name, x.tokens] as const) },
        { label: language.t("usage.recorded.days"), entries: view().days.map((x) => [x.date, x.totalTokens] as const) },
      ]}>{(group) => <Show when={group.entries.length}><details class="mt-2">
        <summary>{group.label}</summary>
        <ul><For each={group.entries}>{([name, tokens]) => <li class="flex justify-between gap-2"><span>{name}</span><span>{number(tokens)}</span></li>}</For></ul>
      </details></Show>}</For>
    </>}</Show>
  </section>
}
