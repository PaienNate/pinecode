import { Popover } from "@kobalte/core/popover"
import { A } from "@solidjs/router"
import { createSignal, For, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { ToolboxToolIcon, type ToolboxKind } from "./icons"
import { useToolboxSettings } from "./use-toolbox"

type ToolItem = {
  key: ToolboxKind
  href: string
  titleKey: "toolbox.item.ssh.title" | "toolbox.item.redis.title" | "toolbox.item.mqtt.title"
  descKey: "toolbox.item.ssh.desc" | "toolbox.item.redis.desc" | "toolbox.item.mqtt.desc"
  mcpName: string
}

const TOOL_ITEMS: readonly ToolItem[] = [
  {
    key: "ssh",
    href: "/ssh",
    titleKey: "toolbox.item.ssh.title",
    descKey: "toolbox.item.ssh.desc",
    mcpName: "pinecode-ssh",
  },
  {
    key: "redis",
    href: "/redis",
    titleKey: "toolbox.item.redis.title",
    descKey: "toolbox.item.redis.desc",
    mcpName: "pinecode-redis",
  },
  {
    key: "mqtt",
    href: "/mqtt",
    titleKey: "toolbox.item.mqtt.title",
    descKey: "toolbox.item.mqtt.desc",
    mcpName: "pinecode-mqtt",
  },
]

export function ToolboxSwitcher() {
  const language = useLanguage()
  const toolbox = useToolboxSettings()
  const [open, setOpen] = createSignal(false)

  const enabledCount = () => {
    const s = toolbox.settings()
    return Number(s.ssh) + Number(s.redis) + Number(s.mqtt)
  }

  return (
    <Popover open={open()} onOpenChange={setOpen} placement="bottom-end" gutter={6}>
      <Popover.Trigger
        type="button"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-xs text-v2-text-text-base transition-colors hover:bg-surface-base-hover"
        title={language.t("toolbox.buttonTooltip")}
      >
        <svg class="h-3.5 w-3.5 text-v2-text-text-muted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <path stroke-linecap="round" stroke-linejoin="round" d="M3 8.5A2.5 2.5 0 0 1 5.5 6h13A2.5 2.5 0 0 1 21 8.5v9A2.5 2.5 0 0 1 18.5 20h-13A2.5 2.5 0 0 1 3 17.5v-9Z" />
          <path stroke-linecap="round" stroke-linejoin="round" d="M8 6V5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v1M3 12h18M10 12v2h4v-2" />
        </svg>
        <span class="hidden sm:inline">{language.t("toolbox.title")}</span>
        <span class="rounded bg-v2-background-bg-deep px-1 py-0.25 text-[10px] font-medium text-v2-text-text-muted">
          {enabledCount()}/3
        </span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content class="z-50 w-80 rounded-xl border border-border-weak-base bg-v2-background-bg-layer-01 p-3 shadow-[var(--v2-elevation-floating)] outline-none">
          <div class="mb-2.5 flex items-start justify-between gap-2">
            <div>
              <div class="text-sm font-medium text-v2-text-text-base">{language.t("toolbox.popoverTitle")}</div>
              <div class="mt-0.5 text-xs text-v2-text-text-muted">{language.t("toolbox.popoverSubtitle")}</div>
            </div>
          </div>

          <div class="flex flex-col gap-2">
            <For each={TOOL_ITEMS}>
              {(item) => {
                const active = () => toolbox.settings()[item.key]
                return (
                  <div
                    class="flex items-start gap-2.5 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-2.5 transition-opacity"
                    classList={{ "opacity-65": !active() }}
                  >
                    <ToolboxToolIcon kind={item.key} />
                    <div class="min-w-0 flex-1">
                      <div class="flex items-center justify-between gap-1.5">
                        <div class="flex min-w-0 items-center gap-1.5">
                          <span class="truncate text-xs font-medium text-v2-text-text-base">
                            {language.t(item.titleKey)}
                          </span>
                          <span class="shrink-0 rounded bg-v2-background-bg-deep px-1.5 py-0.5 font-mono text-[10px] text-v2-text-text-faint">
                            {item.mcpName}
                          </span>
                        </div>
                        <Show when={!active()}>
                          <span class="shrink-0 rounded bg-v2-background-bg-deep px-1.5 py-0.5 text-[10px] text-v2-text-text-faint">
                            {language.t("toolbox.statusDisabled")}
                          </span>
                        </Show>
                      </div>
                      <p class="mt-0.5 text-[11px] leading-snug text-v2-text-text-muted">{language.t(item.descKey)}</p>
                      <Show
                        when={active()}
                        fallback={
                          <A
                            href="/settings?tab=extensions&subtab=builtins"
                            onClick={() => setOpen(false)}
                            class="mt-1.5 inline-flex items-center gap-1 text-[11px] text-v2-text-text-muted no-underline hover:text-v2-text-text-base hover:underline"
                          >
                            {language.t("toolbox.enableInSettings")} →
                          </A>
                        }
                      >
                        <a
                          href={item.href}
                          target="_blank"
                          rel="noopener noreferrer"
                          onClick={() => setOpen(false)}
                          class="mt-1.5 inline-flex items-center gap-1 text-[11px] font-medium text-v2-state-fg-info no-underline hover:underline"
                        >
                          <span>{language.t("toolbox.openWorkspace")}</span>
                          <span aria-hidden="true">↗</span>
                        </a>
                      </Show>
                    </div>
                  </div>
                )
              }}
            </For>
          </div>

          <div class="mt-2.5 border-t border-border-weak-base pt-2">
            <A
              href="/settings?tab=extensions&subtab=builtins"
              onClick={() => setOpen(false)}
              class="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-xs text-v2-text-text-muted no-underline transition-colors hover:bg-surface-base-hover hover:text-v2-text-text-base"
            >
              <span>{language.t("toolbox.manageInSettings")}</span>
              <span aria-hidden="true">→</span>
            </A>
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover>
  )
}
