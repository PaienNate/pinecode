import type { LspServerInfo } from "@opencode/client/promise"
import { type Component, For, Show, createMemo, onCleanup } from "solid-js"
import { createStore } from "solid-js/store"
import { Button } from "@opencode/ui/button"
import { Switch } from "@opencode/ui/switch"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { createExtensionLoad, ExtensionLoadFailed } from "./extension-load"
import { SettingsList } from "./list"

const dotStatus = (status: LspServerInfo["status"]) => {
  switch (status) {
    case "running":
      return "connected"
    case "missing":
      return "needs_auth"
    case "disabled":
      return "disabled"
    default:
      return "ready"
  }
}

export const SettingsLspSection: Component<{
  directory?: string
}> = (props) => {
  const language = useLanguage()
  const server = useServerSDK()
  const [pending, setPending] = createStore<Record<string, boolean>>({})

  const load = createExtensionLoad({
    key: () => props.directory ?? "",
    task: (directory, signal) =>
      server.api.lsp.list(directory ? { location: { directory } } : {}, { signal }).then((res) => res.data),
  })

  onCleanup(
    server.event.on("config.updated", () => {
      load.invalidate()
    }),
  )

  const servers = createMemo(() => {
    const current = load.view()
    return current.status === "ready" ? current.value : []
  })

  const statusLabel = (item: LspServerInfo) => {
    switch (item.status) {
      case "running":
        if (!props.directory && item.activeCount > 1) {
          return language.t("settings.extensions.lsp.status.runningCount", { count: item.activeCount })
        }
        return language.t("settings.extensions.lsp.status.running")
      case "ready":
        return language.t("settings.extensions.lsp.status.ready")
      case "missing":
        return language.t("settings.extensions.lsp.status.missing")
      case "disabled":
        return language.t("settings.extensions.lsp.status.disabled")
    }
  }

  const toggle = (item: LspServerInfo, enabled: boolean) => {
    if (pending[item.id]) return
    setPending(item.id, true)
    const call = enabled ? server.api.lsp.enable({ id: item.id }) : server.api.lsp.disable({ id: item.id })
    void call
      .then(() => load.invalidate())
      .catch((error) => {
        showToast({
          title: language.t("common.requestFailed"),
          description: formatServerError(error, language.t),
        })
      })
      .finally(() => setPending(item.id, false))
  }

  return (
    <div class="settings-section">
      <div class="flex flex-wrap items-start justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 flex-col gap-1">
          <span class="settings-extension-heading text-13-medium">{language.t("settings.extensions.lsp.heading")}</span>
          <span class="text-12-regular text-v2-text-text-muted">{language.t("settings.extensions.lsp.hint")}</span>
        </div>
        <Button
          size="small"
          variant="outline"
          class="shrink-0"
          disabled={load.view().status === "loading"}
          onClick={() => load.invalidate()}
        >
          {language.t("settings.extensions.lsp.refresh")}
        </Button>
      </div>

      <Show
        when={load.view().status !== "loading"}
        fallback={<p class="text-13-regular text-v2-text-text-muted">{language.t("common.loading")}</p>}
      >
        <Show
          when={load.view().status !== "error"}
          fallback={
            <ExtensionLoadFailed
              message={language.t("settings.extensions.lsp.loadFailed")}
              retry={language.t("project.settings.extensions.lsp.retry")}
              onRetry={load.retry}
            />
          }
        >
          <SettingsList variant="catalog">
            <For each={servers()}>
              {(item) => (
                <div class="settings-extension-row settings-mcp-row" data-status={item.enabled ? item.status : "disabled"}>
                  <div class="settings-extension-lead">
                    <span class="settings-mcp-status">
                      <span class="mcp-status-dot" data-status={dotStatus(item.status)} aria-hidden="true" />
                    </span>
                    <div class="flex min-w-0 flex-col gap-0.5">
                      <span class="settings-extension-name truncate">{item.id}</span>
                      <span class="text-11-regular text-v2-text-text-muted truncate" title={item.resolvedPath || item.command}>
                        <bdi dir="ltr">{item.extensions.join(", ")}</bdi>
                        {" · "}
                        <Show
                          when={item.available}
                          fallback={language.t("settings.extensions.lsp.commandMissing", { command: item.command })}
                        >
                          <bdi dir="ltr">{item.resolvedPath || item.command}</bdi>
                        </Show>
                      </span>
                    </div>
                  </div>
                  <div class="settings-extension-trailing">
                    <span class="text-12-regular text-v2-text-text-muted">{statusLabel(item)}</span>
                    <Switch
                      checked={item.enabled}
                      disabled={pending[item.id] === true}
                      hideLabel
                      onChange={(enabled) => toggle(item, enabled)}
                    >
                      {item.id}
                    </Switch>
                  </div>
                </div>
              )}
            </For>
          </SettingsList>
        </Show>
      </Show>
    </div>
  )
}
