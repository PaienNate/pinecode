import { Button } from "@opencode/ui/button"
import { For, Show, createSignal, onCleanup, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"

export function SettingsWebSearch(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const api = useServerSDK().api.websearch
  type Settings = Awaited<ReturnType<typeof api.settings.get>>
  type Report = Awaited<ReturnType<typeof api.test>>[number]
  const [token, setToken] = createSignal("")
  const [settings, setSettings] = createSignal<Settings>()
  const [keys, setKeys] = createSignal<Record<string, string>>({})
  const [reports, setReports] = createSignal<Record<string, Report>>({})
  const [busy, setBusy] = createSignal(false)
  const [notice, setNotice] = createSignal<"failed" | "saved">()
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const options = () => ({
    signal: controller.signal,
    headers: token().trim() ? { Authorization: `Bearer ${token().trim()}` } : undefined,
  })
  const run = async (action: () => Promise<void>) => {
    if (busy()) return
    setBusy(true)
    setNotice(undefined)
    try {
      await action()
    } catch {
      if (!controller.signal.aborted) setNotice("failed")
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }
  const load = () => run(async () => {
    setSettings(await api.settings.get(undefined, options()))
  })
  const change = (patch: Partial<Settings>) => setSettings((current) => current && { ...current, ...patch })
  const move = (i: number, step: number) => {
    const next = [...(settings()?.engines ?? [])]
    const j = i + step
    if (i < 0 || j < 0 || j >= next.length) return
    ;[next[i], next[j]] = [next[j]!, next[i]!]
    change({ engines: next })
  }
  const save = () => run(async () => {
    const current = settings()
    if (!current) return
    const { enabled, engines, searxngURL, engineTimeout, totalTimeout, maxConcurrent } = current
    setSettings(await api.settings.update({ enabled, engines, searxngURL, engineTimeout, totalTimeout, maxConcurrent, keys: keys() }, options()))
    setKeys({})
    setReports({})
    setNotice("saved")
  })
  const probe = (engine?: string) => run(async () => {
    const next = await api.test(engine ? { engine } : {}, options())
    setReports((old) => ({ ...(engine ? old : {}), ...Object.fromEntries(next.map((report) => [report.engine, report])) }))
  })
  const t = language.t
  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <h2 class="settings-tab-title">{t("settings.websearch.title")}</h2>
          {props.headerAction}
        </div>
      </div>
      <div class="settings-tab-body flex flex-col gap-4">
        <p>{t("settings.websearch.description")}</p>
        <form class="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void load() }}>
          <label class="flex flex-col gap-1">
            {t("settings.websearch.admin")}
            <input type="password" autocomplete="off" value={token()} disabled={busy()} onInput={(event) => {
              setToken(event.currentTarget.value)
              setSettings(undefined)
              setKeys({})
              setReports({})
            }} />
          </label>
          <Button type="submit" size="small" disabled={busy()}>{t("settings.websearch.load")}</Button>
        </form>
        <Show when={notice()}>
          <p role="status">{notice() === "saved" ? t("settings.websearch.saved") : t("settings.websearch.failed")}</p>
        </Show>
        <Show when={settings()}>
          {(current) => (
            <fieldset disabled={busy()} class="flex flex-col gap-4">
              <label class="flex items-center gap-2">
                <input type="checkbox" checked={current().enabled} onChange={(event) => change({ enabled: event.currentTarget.checked })} />
                {t("settings.websearch.enabled")}
              </label>
              <label class="flex flex-col gap-1">
                {t("settings.websearch.endpoint")}
                <input type="url" value={current().searxngURL} onInput={(event) => change({ searxngURL: event.currentTarget.value })} />
              </label>
              <div class="flex flex-wrap gap-3">
                <For each={["engineTimeout", "totalTimeout", "maxConcurrent"] as const}>
                  {(field) => <label class="flex flex-col gap-1">
                    {t(`settings.websearch.${field}`)}
                    <input type="number" min="1" max={field === "engineTimeout" ? 60 : field === "totalTimeout" ? 120 : 11}
                      value={current()[field]} onChange={(event) => change({ [field]: event.currentTarget.valueAsNumber })} />
                  </label>}
                </For>
              </div>
              <div class="flex flex-wrap gap-2">
                <Button size="small" disabled={busy() || current().engines.length === 0} onClick={save}>{t("settings.websearch.save")}</Button>
                <Button size="small" disabled={busy()} onClick={() => void probe()}>{t("settings.websearch.testAll")}</Button>
              </div>
              <p>{t("settings.websearch.testHint")}</p>
              <div data-component="settings-list">
                <For each={[...current().engines, ...current().available.filter((name) => !current().engines.includes(name))]}>
                  {(name) => {
                    const index = () => current().engines.indexOf(name)
                    return <div data-component="settings-row" class="flex flex-wrap items-center gap-2">
                      <label class="flex items-center gap-2">
                        <input type="checkbox" checked={index() >= 0} onChange={(event) => change({ engines: event.currentTarget.checked
                          ? [...current().engines, name] : current().engines.filter((engine) => engine !== name) })} />
                        {name}
                      </label>
                      <Button size="small" aria-label={t("settings.websearch.up")} disabled={index() <= 0} onClick={() => move(index(), -1)}>↑</Button>
                      <Button size="small" aria-label={t("settings.websearch.down")} disabled={index() < 0 || index() >= current().engines.length - 1} onClick={() => move(index(), 1)}>↓</Button>
                      <Show when={Object.hasOwn(current().keyConfigured, name)}>
                        <input type="password" autocomplete="off" aria-label={`${name} ${t("settings.websearch.key")}`}
                          placeholder={current().keyConfigured[name] ? t("settings.websearch.keySet") : t("settings.websearch.key")}
                          value={keys()[name] ?? ""} onInput={(event) => {
                            const value = event.currentTarget.value
                            setKeys((old) => {
                              const next = { ...old }
                              if (value) next[name] = value
                              else delete next[name]
                              return next
                            })
                          }} />
                        <Show when={current().keyConfigured[name]}>
                          <Button size="small" onClick={() => setKeys((old) => ({ ...old, [name]: "" }))}>
                            {keys()[name] === "" ? t("settings.websearch.keyClearing") : t("settings.websearch.keyClear")}
                          </Button>
                        </Show>
                      </Show>
                      <Button size="small" disabled={busy()} onClick={() => void probe(name)}>{t("settings.websearch.test")}</Button>
                      <Show when={reports()[name]}>
                        {(report) => <output aria-live="polite" class="w-full">
                          {t(`settings.websearch.status.${report().status}`)} · {report().results} · {report().tookMs} ms
                          {report().reason ? ` — ${report().reason}` : ""}
                        </output>}
                      </Show>
                    </div>
                  }}
                </For>
              </div>
            </fieldset>
          )}
        </Show>
      </div>
    </>
  )
}
