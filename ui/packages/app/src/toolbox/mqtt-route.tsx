import { Title } from "@solidjs/meta"
import { createSignal, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { EmbeddedVueFrame } from "./embedded-frame"
import { ToolboxToolIcon, useToolboxFavicon } from "./icons"
import { useToolboxSettings } from "./use-toolbox"

export default function MQTTRoute() {
  useToolboxFavicon("mqtt")
  const language = useLanguage()
  const t = language.t
  const toolbox = useToolboxSettings()
  const [reloadKey, setReloadKey] = createSignal(0)

  return (
    <section class="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden bg-v2-background-bg-base">
      <Title>{`${t("mqtt.title")} · PineCode`}</Title>

      <Show
        when={toolbox.settings().mqtt}
        fallback={
          <div class="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
            <div class="text-base font-medium text-v2-text-text-base">{t("mqtt.disabledTitle")}</div>
            <p class="max-w-md text-xs leading-relaxed text-v2-text-text-muted">{t("mqtt.disabledDesc")}</p>
            <button
              type="button"
              disabled={toolbox.isSaving()}
              onClick={() => void toolbox.update({ mqtt: true })}
              class="rounded-md border border-v2-state-border-info bg-v2-state-bg-info px-3.5 py-1.5 text-xs font-medium text-v2-state-fg-info transition-opacity hover:opacity-90 disabled:opacity-50"
            >
              {t("mqtt.enableButton")}
            </button>
          </div>
        }
      >
        <header class="flex shrink-0 items-center justify-between gap-2 border-b border-border-weak-base bg-v2-background-bg-deep px-3 py-1.5">
          <div class="flex min-w-0 items-center gap-2">
            <ToolboxToolIcon kind="mqtt" size="sm" />
            <span class="text-xs font-semibold text-v2-text-text-base">{t("mqtt.title")}</span>
            <span class="rounded border border-v2-state-border-success bg-v2-state-bg-success px-1.5 py-0.5 font-mono text-[10px] text-v2-state-fg-success">
              AI · pinecode-mqtt
            </span>
            <span class="hidden text-[11px] text-v2-text-text-muted sm:inline">{t("mqtt.subtitle")}</span>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <button
              type="button"
              onClick={() => setReloadKey((k) => k + 1)}
              class="rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-xs text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
            >
              {t("mqtt.reloadFrame")}
            </button>
          </div>
        </header>

        <EmbeddedVueFrame src="/mqttui/" title={t("mqtt.title")} reloadKey={reloadKey()} />
      </Show>
    </section>
  )
}
