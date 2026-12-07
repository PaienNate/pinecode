import { Button } from "@opencode/ui/button"
import { For, Show, createSignal, onCleanup, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"

// The prewalk page. It shows the economics rather than hiding them: the whole
// feature is a bet that the remaining work is cheap enough for a cheaper model,
// and a reader cannot make that bet without seeing what each target costs and
// how much it can hold.
export function SettingsPrewalk(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const api = useServerSDK().api.prewalk
  type Settings = Awaited<ReturnType<typeof api.settings.get>>
  const [settings, setSettings] = createSignal<Settings>()
  const [judgeKey, setJudgeKey] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const [notice, setNotice] = createSignal<"failed" | "saved">()
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const options = () => ({ signal: controller.signal })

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

  const load = () => run(async () => { setSettings(await api.settings.get(undefined, options())) })
  onMount(() => void load())

  const change = (patch: Partial<Settings>) => setSettings((current) => current && { ...current, ...patch })

  const save = () => run(async () => {
    const current = settings()
    if (!current) return
    setSettings(await api.settings.update({
      enabled: current.enabled,
      from: current.from,
      into: current.into,
      auto: current.auto,
      autoTarget: current.autoTarget,
      threshold: current.threshold,
      escalateTimeoutMs: current.escalateTimeoutMs,
      judgeURL: current.judgeURL,
      judgeModel: current.judgeModel,
      judgeTimeout: current.judgeTimeout,
      ...(judgeKey() ? { judgeKey: judgeKey() } : {}),
    }, options()))
    setJudgeKey("")
    setNotice("saved")
  })

  const t = language.t
  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <h2 class="settings-tab-title">{t("settings.prewalk.title")}</h2>
          {props.headerAction}
        </div>
      </div>
      <div class="settings-tab-body flex flex-col gap-4">
        <p>{t("settings.prewalk.description")}</p>
        <div class="flex flex-wrap gap-2">
          <Button size="small" disabled={busy()} onClick={() => void load()}>{t("settings.prewalk.reload")}</Button>
          <Button size="small" disabled={busy() || !settings()} onClick={() => void save()}>{t("settings.prewalk.save")}</Button>
        </div>
        <Show when={notice()}>
          <p role="status">{notice() === "saved" ? t("settings.prewalk.saved") : t("settings.prewalk.failed")}</p>
        </Show>
        <Show when={settings()}>
          {(current) => (
            <fieldset disabled={busy()} class="flex flex-col gap-4">
              <label class="flex items-center gap-2">
                <input type="checkbox" checked={current().enabled} onChange={(event) => change({ enabled: event.currentTarget.checked })} />
                {t("settings.prewalk.enabled")}
              </label>

              <label class="flex flex-col gap-1">
                {t("settings.prewalk.into")}
                <select value={current().into} onChange={(event) => change({ into: event.currentTarget.value })}>
                  <option value="">{t("settings.prewalk.intoNone")}</option>
                  <For each={current().targets}>
                    {(target) => (
                      <option value={target.model}>
                        {target.model}
                        {target.price ? ` · ${target.price}` : ""}
                        {target.netTokens ? ` · ${Math.round(target.netTokens / 1000)}k` : ""}
                      </option>
                    )}
                  </For>
                </select>
              </label>

              <Show when={current().warning}>
                <p role="status" class="settings-prewalk-warning">{current().warning}</p>
              </Show>

              <label class="flex flex-col gap-1">
                {t("settings.prewalk.from")}
                <select value={current().from} onChange={(event) => change({ from: event.currentTarget.value })}>
                  <option value="">{t("settings.prewalk.fromDefault")}</option>
                  <For each={current().targets}>
                    {(target) => (
                      <option value={target.model}>
                        {target.model}
                        {target.price ? ` · ${target.price}` : ""}
                        {target.netTokens ? ` · ${Math.round(target.netTokens / 1000)}k` : ""}
                      </option>
                    )}
                  </For>
                </select>
              </label>

              <label class="flex flex-col gap-1">
                {t("settings.prewalk.auto")}
                <select value={current().auto} onChange={(event) => change({ auto: event.currentTarget.value as Settings["auto"] })}>
                  <option value="off">{t("settings.prewalk.autoOff")}</option>
                  <option value="suggest">{t("settings.prewalk.autoSuggest")}</option>
                  <option value="on">{t("settings.prewalk.autoOn")}</option>
                  <option value="escalate">{t("settings.prewalk.autoEscalate")}</option>
                </select>
              </label>

              <Show when={current().auto !== "off"}>
                <label class="flex flex-col gap-1">
                  {t("settings.prewalk.autoTarget")}
                  <select value={current().autoTarget} onChange={(event) => change({ autoTarget: event.currentTarget.value })}>
                    <option value="">{t("settings.prewalk.autoTargetSame")}</option>
                    <option value="@initial">{t("settings.prewalk.autoTargetInitial")}</option>
                    <For each={current().targets}>
                      {(target) => (
                        <option value={target.model}>
                          {target.model}
                          {target.price ? ` · ${target.price}` : ""}
                          {target.netTokens ? ` · ${Math.round(target.netTokens / 1000)}k` : ""}
                        </option>
                      )}
                    </For>
                  </select>
                </label>
                <p>{t("settings.prewalk.autoHint")}</p>
                <label class="flex flex-col gap-1">
                  {t("settings.prewalk.judgeURL")}
                  <input type="text" value={current().judgeURL} onChange={(event) => change({ judgeURL: event.currentTarget.value })} />
                </label>
                <label class="flex flex-col gap-1">
                  {t("settings.prewalk.judgeModel")}
                  <input type="text" value={current().judgeModel} onChange={(event) => change({ judgeModel: event.currentTarget.value })} />
                </label>
                <label class="flex flex-col gap-1">
                  {t("settings.prewalk.judgeKey")}
                  <input
                    type="password"
                    placeholder={current().judgeKeyConfigured ? t("settings.prewalk.judgeKeySet") : ""}
                    value={judgeKey()}
                    onChange={(event) => setJudgeKey(event.currentTarget.value)}
                  />
                </label>
              </Show>
            </fieldset>
          )}
        </Show>
      </div>
    </>
  )
}
