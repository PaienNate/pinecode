import { For, Show, type Component } from "solid-js"
import { Switch } from "@opencode/ui/switch"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { showToast } from "@/shell/notifications/toast"
import { ToolboxToolIcon } from "@/toolbox/icons"
import { useToolboxSettings, type ToolboxSettingsState } from "@/toolbox/use-toolbox"

type BuiltinSkillItem = {
  key: keyof ToolboxSettingsState
  href: string
  titleKey: "toolbox.item.ssh.title" | "toolbox.item.redis.title" | "toolbox.item.mqtt.title"
  descKey: "toolbox.item.ssh.desc" | "toolbox.item.redis.desc" | "toolbox.item.mqtt.desc"
  mcpName: string
}

const BUILTIN_ITEMS: readonly BuiltinSkillItem[] = [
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

export const SettingsBuiltinSkillsSection: Component = () => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const toolbox = useToolboxSettings({
    serverKey: () => serverSdk.url || "local",
    api: () => serverSdk.api,
  })

  const handleToggle = (key: keyof ToolboxSettingsState, enabled: boolean) => {
    void toolbox.update({ [key]: enabled }).catch((error) => {
      showToast({
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    })
  }

  return (
    <div class="settings-section">
      <div class="flex flex-col gap-1">
        <span class="settings-extension-heading text-13-medium">
          {language.t("settings.extensions.builtins.heading")}
        </span>
        <p class="m-0 text-12-regular text-v2-text-text-muted">
          {language.t("settings.extensions.builtins.description")}
        </p>
      </div>

      <SettingsList variant="catalog">
        <For each={BUILTIN_ITEMS}>
          {(item) => {
            const enabled = () => toolbox.settings()[item.key]
            return (
              <div class="settings-extension-row">
                <div class="settings-extension-lead min-w-0 items-center gap-2.5">
                  <ToolboxToolIcon kind={item.key} />
                  <div class="flex min-w-0 flex-col gap-0.5">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="settings-extension-name truncate">{language.t(item.titleKey)}</span>
                      <span class="rounded bg-v2-background-bg-deep px-1.5 py-0.5 font-mono text-[10px] text-v2-text-text-muted">
                        {item.mcpName}
                      </span>
                    </div>
                    <span class="text-11-regular text-v2-text-text-muted">{language.t(item.descKey)}</span>
                  </div>
                </div>
                <div class="settings-extension-trailing items-center gap-2.5">
                  <Show when={enabled()}>
                    <a
                      href={item.href}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="inline-flex items-center gap-1 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-11-medium text-v2-text-text-base no-underline transition-colors hover:bg-surface-base-hover"
                    >
                      <span>{language.t("toolbox.openNewTab")}</span>
                      <span aria-hidden="true">↗</span>
                    </a>
                  </Show>
                  <Switch
                    checked={enabled()}
                    disabled={toolbox.isSaving()}
                    hideLabel
                    onChange={(next) => handleToggle(item.key, next)}
                  >
                    {language.t(item.titleKey)}
                  </Switch>
                </div>
              </div>
            )
          }}
        </For>
      </SettingsList>
    </div>
  )
}
