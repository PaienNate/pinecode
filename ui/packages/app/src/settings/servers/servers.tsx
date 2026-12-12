import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { createMemo, For, Show, type Component } from "solid-js"
import { ServerRowMenu } from "@/servers/registry/row-menu"
import { ServerHealthIndicator } from "@/servers/registry/row"
import { PluginServerRow } from "@/servers/registry/plugin-row"
import { AddServerMenu } from "@/servers/registry/add-menu"
import { useLanguage } from "@/runtime/i18n/language"
import { ServerConnection } from "@/runtime/server/registry"
import { useServerCollectionController } from "@/servers/registry/controller"
import { DialogServer } from "@/servers/connect/dialog"
import { SettingsList } from "@/settings/list"
import { createServerShellController } from "@/settings/general/controllers"
import { ServerSystemDashboard } from "./dashboard"
import type { SettingsServer } from "./inventory"
import { serverPagesConnection, unauthorizedHttpServer } from "./machine"
import "@/settings/settings.css"

/** The single server instance summary and system monitor dashboard. */
export const SettingsServerGeneral: Component<{ entry: SettingsServer }> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const controller = useServerCollectionController()
  const health = createMemo(() => controller.collection.health()[props.entry.key])
  const serverURL = createMemo(() => (props.entry.connection ? ServerConnection.http(props.entry.connection)?.url : undefined))

  const edit = (server: ServerConnection.Http) =>
    void dialog.push(() => <DialogServer mode="edit" server={server} />)

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <div class="flex flex-wrap items-center gap-2">
              <h2 class="settings-tab-title">{language.t("settings.section.server")}</h2>
              <span class="inline-flex min-w-0 items-center gap-1.5 rounded-full border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 py-0.5 text-11-regular text-v2-text-text-muted">
                <ServerHealthIndicator health={health()} />
                <bdi class="truncate text-v2-text-text-base" dir="auto">
                  {props.entry.name}
                </bdi>
                <Show when={serverURL()}>
                  {(url) => (
                    <bdi class="truncate font-mono text-[10px] opacity-80" dir="ltr">
                      · {url()}
                    </bdi>
                  )}
                </Show>
              </span>
            </div>
            <span class="text-11-regular text-v2-text-text-muted">
              {language.t("settings.server.header.description")}
            </span>
          </div>
          <Show when={unauthorizedHttpServer(props.entry.availability)}>
            {(http) => (
              <div class="settings-tab-header-actions">
                <Button size="small" variant="neutral" onClick={() => edit(http())}>
                  {language.t("server.action.authenticate")}
                </Button>
              </div>
            )}
          </Show>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned">
        <Show when={serverPagesConnection(props.entry.availability)} keyed>
          {(server) => (
            <section class="settings-section">
              <h3 class="settings-section-title">{language.t("settings.server.section.monitor")}</h3>
              <ServerSystemDashboard server={server} />
            </section>
          )}
        </Show>
      </div>
    </>
  )
}

/** Every server, each with its connection and terminal shell. */
export const SettingsServerList: Component<{
  servers: readonly SettingsServer[]
  /** The server whose shell row search results reveal. */
  selected?: string
  onAddServer: () => void
  onServerChange: (server: ServerConnection.Any) => void
}> = (props) => {
  const language = useLanguage()
  const controller = useServerCollectionController()

  return (
    <>
      <SettingsServersHeader title={language.t("settings.tab.servers")} onAddServer={props.onAddServer} />

      <div class="settings-tab-body settings-tab-body--sectioned">
        <For each={props.servers}>
          {(entry) => (
            <section
              class="settings-section settings-server-connection"
              data-component="settings-server-connection"
              data-server-hidden={controller.connection.isHidden(entry.key) ? "true" : undefined}
              aria-label={entry.name}
            >
              <SettingsList>
                <ServerConnectionRow
                  entry={entry}
                  onServerChange={props.onServerChange}
                  shellMenu
                  action={entry.key === props.selected ? undefined : `settings-shell:${entry.key}`}
                />
              </SettingsList>
            </section>
          )}
        </For>
      </div>
    </>
  )
}

function SettingsServersHeader(props: { title: string; onAddServer: () => void }) {
  const language = useLanguage()

  return (
    <div class="settings-tab-header">
      <div class="settings-tab-header-row">
        <div class="flex min-w-0 flex-col gap-1">
          <h2 class="settings-tab-title">{props.title}</h2>
          <span class="text-11-regular text-v2-text-text-muted">{language.t("settings.servers.description")}</span>
        </div>
        <div class="settings-tab-header-actions">
          <AddServerMenu onAddServer={props.onAddServer} />
        </div>
      </div>
    </div>
  )
}

function ServerConnectionRow(props: {
  entry: SettingsServer
  onServerChange?: (server: ServerConnection.Any) => void
  shellMenu?: boolean
  /** Search reveals the row with the default action; the Servers page names the other servers' rows apart. */
  action?: string
}) {
  const dialog = useDialog()
  const language = useLanguage()
  const controller = useServerCollectionController()
  const health = createMemo(() => controller.collection.health()[props.entry.key])
  const hidden = () => controller.connection.isHidden(props.entry.key)

  const edit = (server: ServerConnection.Http) =>
    void dialog.push(() => <DialogServer mode="edit" server={server} onSave={props.onServerChange} />)

  return (
    <Show
      when={props.entry.source?.entry.row ? props.entry.key : undefined}
      keyed
      fallback={
        <Show when={props.entry.connection}>
          {(server) => (
            <div class="settings-servers-row">
              <div class="settings-servers-lead">
                <ServerHealthIndicator health={health()} />
                <div class="settings-servers-copy">
                  <span class="flex min-w-0 items-center gap-1.5">
                    <bdi class="settings-servers-name truncate" dir="auto">
                      {props.entry.name}
                    </bdi>
                    <Show when={hidden()}>
                      <span class="shrink-0 rounded-[3px] border border-v2-border-border-base px-1 py-0.5 text-[9px] leading-none text-v2-text-text-muted">
                        {language.t("settings.servers.hidden")}
                      </span>
                    </Show>
                  </span>
                  <bdi class="settings-servers-meta" dir="ltr">
                    {ServerConnection.http(server())?.url}
                  </bdi>
                </div>
              </div>
              <div class="settings-servers-actions">
                <Show when={unauthorizedHttpServer(props.entry.availability)}>
                  {(http) => (
                    <Button size="small" variant="neutral" onClick={() => edit(http())}>
                      {language.t("server.action.authenticate")}
                    </Button>
                  )}
                </Show>
                <Show
                  when={props.shellMenu && serverPagesConnection(props.entry.availability)}
                  keyed
                  fallback={<ServerRowMenu server={server()} domain={controller} onEdit={edit} />}
                >
                  {(ready) => (
                    <ServerRowMenu
                      server={server()}
                      domain={controller}
                      onEdit={edit}
                      shell={createServerShellController(() => ready)}
                      action={props.action ?? "settings-shell"}
                    />
                  )}
                </Show>
              </div>
            </div>
          )}
        </Show>
      }
    >
      {(key) => <PluginServerRow server={key} controller={controller} />}
    </Show>
  )
}
