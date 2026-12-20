import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { Checkbox } from "@opencode/ui/checkbox"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { For, Show, createMemo, createSignal, onCleanup, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { SettingsRow } from "@/settings/row"
import { showToast } from "@/shell/notifications/toast"

export function SettingsWebSearch(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const api = useServerSDK().api.websearch
  type Settings = Awaited<ReturnType<typeof api.settings.get>>
  type Report = Awaited<ReturnType<typeof api.test>>[number]

  const [settings, setSettings] = createSignal<Settings>()
  const [savedSnapshot, setSavedSnapshot] = createSignal("")
  const [keys, setKeys] = createSignal<Record<string, string>>({})
  const [reports, setReports] = createSignal<Record<string, Report>>({})
  const [loading, setLoading] = createSignal(true)
  const [busy, setBusy] = createSignal(false)
  const [probingEngine, setProbingEngine] = createSignal<string | undefined>()
  const [loadError, setLoadError] = createSignal<string>()
  const controller = new AbortController()
  onCleanup(() => controller.abort())

  const options = () => ({ signal: controller.signal })
  const serialize = (s: Settings) =>
    JSON.stringify({
      enabled: s.enabled,
      engines: s.engines,
      searxngURL: s.searxngURL,
      engineTimeout: s.engineTimeout,
      totalTimeout: s.totalTimeout,
      maxConcurrent: s.maxConcurrent,
      webfetchValidateIP: s.webfetchValidateIP,
    })

  const dirty = createMemo(() => {
    const current = settings()
    if (!current) return false
    return serialize(current) !== savedSnapshot() || Object.keys(keys()).length > 0
  })

  const load = async () => {
    setLoading(true)
    setLoadError(undefined)
    try {
      const next = await api.settings.get(undefined, options())
      setSettings(next)
      setSavedSnapshot(serialize(next))
      setKeys({})
    } catch (error) {
      if (!controller.signal.aborted) setLoadError(formatServerError(error, language.t))
    } finally {
      if (!controller.signal.aborted) setLoading(false)
    }
  }
  onMount(() => void load())

  const change = (patch: Partial<Settings>) => setSettings((current) => current && { ...current, ...patch })

  const move = (i: number, step: number) => {
    const next = [...(settings()?.engines ?? [])]
    const j = i + step
    if (i < 0 || j < 0 || j >= next.length) return
    ;[next[i], next[j]] = [next[j], next[i]]
    change({ engines: next })
  }

  const save = async () => {
    const current = settings()
    if (!current || busy()) return
    setBusy(true)
    try {
      const { enabled, engines, searxngURL, engineTimeout, totalTimeout, maxConcurrent, webfetchValidateIP } = current
      const updated = await api.settings.update(
        { enabled, engines, searxngURL, engineTimeout, totalTimeout, maxConcurrent, webfetchValidateIP, keys: keys() },
        options(),
      )
      setSettings(updated)
      setSavedSnapshot(serialize(updated))
      setKeys({})
      setReports({})
      showToast({ variant: "success", title: language.t("settings.websearch.saved") })
    } catch (error) {
      if (!controller.signal.aborted) {
        showToast({ variant: "error", title: formatServerError(error, language.t) })
      }
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }

  const probe = async (engine?: string) => {
    if (busy() || probingEngine()) return
    setProbingEngine(engine ?? "all")
    try {
      const next = await api.test(engine ? { engine } : {}, options())
      setReports((old) => ({
        ...(engine ? old : {}),
        ...Object.fromEntries(next.map((report) => [report.engine, report])),
      }))
    } catch (error) {
      if (!controller.signal.aborted) {
        showToast({ variant: "error", title: formatServerError(error, language.t) })
      }
    } finally {
      if (!controller.signal.aborted) setProbingEngine(undefined)
    }
  }

  const badgeVariant = (status: string): "accent" | "neutral" | "danger" => {
    if (status === "ok") return "accent"
    if (status === "empty") return "neutral"
    return "danger"
  }

  const orderedEngines = createMemo(() => {
    const current = settings()
    if (!current) return []
    return [...current.engines, ...current.available.filter((name) => !current.engines.includes(name))]
  })

  const t = language.t
  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{t("settings.websearch.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.websearch.description")}</p>
          </div>
          <div class="settings-tab-header-actions">
            {props.headerAction}
            <Show when={settings()}>
              {(current) => (
                <>
                  <Button
                    size="small"
                    variant="outline"
                    disabled={busy() || !!probingEngine()}
                    onClick={() => void probe()}
                  >
                    {t("settings.websearch.testAll")}
                  </Button>
                  <Button
                    size="small"
                    variant="submit"
                    disabled={busy() || !dirty() || current().engines.length === 0}
                    onClick={() => void save()}
                  >
                    {t("settings.websearch.save")}
                  </Button>
                </>
              )}
            </Show>
          </div>
        </div>
      </div>

      <div class="settings-tab-body">
        <Show when={loading() && !settings()}>
          <div class="flex items-center justify-center gap-2 py-12 text-13-regular text-v2-text-text-muted">
            <Loader />
            <span>{t("common.loading")}</span>
          </div>
        </Show>

        <Show when={loadError()}>
          {(err) => (
            <div
              role="alert"
              class="flex items-center justify-between gap-3 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger px-3.5 py-2.5 text-13-regular text-v2-state-fg-danger"
            >
              <span>{err()}</span>
              <Button size="small" variant="outline" onClick={() => void load()}>
                {t("common.retry")}
              </Button>
            </div>
          )}
        </Show>

        <Show when={settings()}>
          {(current) => (
            <div class="flex flex-col gap-6">
              <section class="settings-section">
                <h3 class="settings-section-title">{t("settings.websearch.section.general")}</h3>
                <SettingsList>
                  <SettingsRow title={t("settings.websearch.enabled")}>
                    <Switch
                      hideLabel
                      checked={current().enabled}
                      disabled={busy()}
                      onChange={(checked) => change({ enabled: checked })}
                    >
                      {t("settings.websearch.enabled")}
                    </Switch>
                  </SettingsRow>
                  <SettingsRow
                    title={t("settings.websearch.webfetchValidateIP")}
                    description={t("settings.websearch.webfetchValidateIPDescription")}
                  >
                    <div data-action="settings-websearch-webfetch-validate-ip">
                      <Switch
                        hideLabel
                        checked={current().webfetchValidateIP}
                        disabled={busy()}
                        onChange={(checked) => change({ webfetchValidateIP: checked })}
                      >
                        {t("settings.websearch.webfetchValidateIP")}
                      </Switch>
                    </div>
                  </SettingsRow>
                  <SettingsRow title={t("settings.websearch.endpoint")}>
                    <TextInput
                      type="url"
                      class="w-full sm:w-64"
                      disabled={busy()}
                      placeholder="https://searx.example.com"
                      value={current().searxngURL}
                      onInput={(event) => change({ searxngURL: event.currentTarget.value })}
                    />
                  </SettingsRow>
                  <div class="grid grid-cols-1 gap-3 py-3 sm:grid-cols-3">
                    <For each={["engineTimeout", "totalTimeout", "maxConcurrent"] as const}>
                      {(field) => (
                        <Field class="min-w-0">
                          <Field.Label>{t(`settings.websearch.${field}`)}</Field.Label>
                          <TextInput
                            class="!w-full min-w-0"
                            type="number"
                            numeric
                            min="1"
                            max={field === "engineTimeout" ? 60 : field === "totalTimeout" ? 120 : 11}
                            disabled={busy()}
                            value={String(current()[field])}
                            onInput={(event) => {
                              const v = event.currentTarget.valueAsNumber
                              if (Number.isFinite(v) && v >= 1) change({ [field]: Math.round(v) })
                            }}
                          />
                        </Field>
                      )}
                    </For>
                  </div>
                </SettingsList>
              </section>

              <section class="settings-section">
                <div class="flex flex-col gap-1">
                  <h3 class="settings-section-title">{t("settings.websearch.section.engines")}</h3>
                  <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.websearch.testHint")}</p>
                </div>
                <SettingsList>
                  <For each={orderedEngines()}>
                    {(name) => {
                      const index = () => current().engines.indexOf(name)
                      const enabled = () => index() >= 0
                      const hasKeyField = () => Object.hasOwn(current().keyConfigured, name)
                      const keyConfigured = () => Boolean(current().keyConfigured[name])
                      const isClearing = () => keys()[name] === ""
                      const report = () => reports()[name]
                      const isProbing = () => probingEngine() === name || probingEngine() === "all"

                      return (
                        <div class="flex flex-col gap-2.5 border-b-[0.5px] border-v2-border-border-base py-3 last:border-b-0">
                          <div class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex min-w-0 items-center gap-2.5">
                              <Checkbox
                                appearance="compact"
                                checked={enabled()}
                                disabled={busy()}
                                onChange={(checked) =>
                                  change({
                                    engines: checked
                                      ? [...current().engines, name]
                                      : current().engines.filter((engine) => engine !== name),
                                  })
                                }
                              >
                                <span class="text-13-medium text-v2-text-text-base">{name}</span>
                              </Checkbox>
                              <Show when={enabled()}>
                                <Badge variant="subtle">#{index() + 1}</Badge>
                              </Show>
                              <Show when={keyConfigured() && !isClearing()}>
                                <Badge variant="neutral">{t("settings.websearch.keySet")}</Badge>
                              </Show>
                            </div>

                            <div class="flex items-center gap-1">
                              <IconButton
                                variant="ghost-muted"
                                size="small"
                                aria-label={t("settings.websearch.up")}
                                disabled={busy() || index() <= 0}
                                icon={<Icon name="chevron-up" />}
                                onClick={() => move(index(), -1)}
                              />
                              <IconButton
                                variant="ghost-muted"
                                size="small"
                                aria-label={t("settings.websearch.down")}
                                disabled={busy() || index() < 0 || index() >= current().engines.length - 1}
                                icon={<Icon name="chevron-down" />}
                                onClick={() => move(index(), 1)}
                              />
                              <Button
                                size="small"
                                variant="ghost-muted"
                                disabled={busy() || !!probingEngine()}
                                onClick={() => void probe(name)}
                              >
                                {isProbing() ? "..." : t("settings.websearch.test")}
                              </Button>
                            </div>
                          </div>

                          <Show when={hasKeyField()}>
                            <div class="flex flex-wrap items-center gap-2 sm:pl-6">
                              <TextInput
                                type="password"
                                autocomplete="off"
                                appearance="small"
                                class="w-full min-w-0 flex-1 sm:w-auto sm:min-w-[200px]"
                                disabled={busy() || isClearing()}
                                aria-label={`${name} ${t("settings.websearch.key")}`}
                                placeholder={keyConfigured() ? t("settings.websearch.keySet") : t("settings.websearch.key")}
                                value={keys()[name] ?? ""}
                                onInput={(event) => {
                                  const value = event.currentTarget.value
                                  setKeys((old) => {
                                    const next = { ...old }
                                    if (value) next[name] = value
                                    else delete next[name]
                                    return next
                                  })
                                }}
                              />
                              <Show when={keyConfigured()}>
                                <Button
                                  size="small"
                                  variant={isClearing() ? "warning" : "ghost-muted"}
                                  disabled={busy()}
                                  onClick={() =>
                                    setKeys((old) => {
                                      const next = { ...old }
                                      if (next[name] === "") delete next[name]
                                      else next[name] = ""
                                      return next
                                    })
                                  }
                                >
                                  {isClearing() ? t("settings.websearch.keyClearing") : t("settings.websearch.keyClear")}
                                </Button>
                              </Show>
                            </div>
                          </Show>

                          <Show when={report()}>
                            {(r) => (
                              <output
                                aria-live="polite"
                                class="flex flex-wrap items-center gap-2 text-12-regular text-v2-text-text-muted sm:pl-6"
                              >
                                <Badge variant={badgeVariant(r().status)}>
                                  {t(`settings.websearch.status.${r().status}`)}
                                </Badge>
                                <span>{t("settings.websearch.resultsCount", { count: r().results })}</span>
                                <span>·</span>
                                <span class="tabular-nums">{r().tookMs} ms</span>
                                <Show when={r().reason}>
                                  <span class="break-words text-v2-text-text-muted">— {r().reason}</span>
                                </Show>
                              </output>
                            )}
                          </Show>
                        </div>
                      )
                    }}
                  </For>
                </SettingsList>
              </section>
            </div>
          )}
        </Show>
      </div>
    </>
  )
}
