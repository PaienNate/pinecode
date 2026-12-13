import {
  type AgentPluginInfo,
  type AgentPluginInspectData,
  type AgentPluginMarketplaceItem,
} from "@opencode/client/promise"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { IconButton } from "@opencode/ui/icon-button"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { type Component, createMemo, createSignal, For, Show } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { ExtensionLoadFailed } from "@/settings/extension-load"
import { SettingsList } from "@/settings/list"
import { showToast } from "@/shell/notifications/toast"

const formatLabelKeys = {
  claude: "settings.extensions.plugins.format.claude",
  codex: "settings.extensions.plugins.format.codex",
  agent: "settings.extensions.plugins.format.agent",
} as const

const scopeLabelKeys = {
  global: "settings.extensions.plugins.scope.global",
  project: "settings.extensions.plugins.scope.project",
} as const

const originLabelKeys = {
  managed: "settings.extensions.plugins.origin.managed",
  external: "settings.extensions.plugins.origin.external",
} as const

function pluginDotStatus(item: AgentPluginInfo) {
  if (item.enabled) return "connected"
  if (item.requiresExplicitEnable) return "needs_auth"
  return "disabled"
}

export const SettingsAgentPluginsSection: Component<{
  directory?: string
  onChanged?: () => void
}> = (props) => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const dialog = useDialog()
  const queryClient = useQueryClient()
  const [expanded, setExpanded] = createStore<Record<string, boolean>>({})
  const [pending, setPending] = createStore<Record<string, boolean>>({})

  const locationArg = () => (props.directory ? { location: { directory: props.directory } } : {})

  const pluginsQuery = useQuery(() => {
    const connected = serverSdk.connection.status() === "connected"
    const directory = props.directory
    const arg = directory ? { location: { directory } } : {}
    return {
      queryKey: serverSdk.api.plugin.list.queryKey(arg),
      queryFn: connected ? () => serverSdk.api.plugin.list(directory ? { location: { directory } } : {}) : skipToken,
    }
  })

  const payload = () => (pluginsQuery.isPending ? undefined : pluginsQuery.data)
  const plugins = createMemo(() => payload()?.data ?? [])
  const managedDir = () => payload()?.managedDir ?? ""

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: serverSdk.api.plugin.list.queryKey(locationArg()) })
    props.onChanged?.()
  }

  const toggleMutation = useMutation(() => ({
    mutationFn: async (input: { pluginID: string; enabled: boolean }) => {
      const req = { pluginID: input.pluginID, ...locationArg() }
      return input.enabled ? serverSdk.api.plugin.enable(req) : serverSdk.api.plugin.disable(req)
    },
    onMutate: (input) => {
      setPending(input.pluginID, true)
    },
    onSuccess: () => {
      invalidate()
    },
    onError: (error: unknown) => {
      showToast({
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    },
    onSettled: (_data, _err, input) => {
      setPending(input.pluginID, false)
    },
  }))

  const openInstallDialog = () =>
    void dialog.show(() => <DialogAgentPluginInstall directory={props.directory} onInstalled={invalidate} />)

  const openRemoveDialog = (item: AgentPluginInfo) =>
    void dialog.show(() => (
      <DialogAgentPluginRemove plugin={item} directory={props.directory} onRemoved={invalidate} />
    ))

  const toggleDetails = (id: string) => {
    setExpanded(id, (prev) => !prev)
  }

  return (
    <div class="settings-section">
      <div class="flex flex-wrap items-start justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 flex-col gap-1">
          <span class="settings-extension-heading text-13-medium">
            {language.t("settings.extensions.plugins.heading")}
          </span>
          <span class="text-12-regular text-v2-text-text-muted">
            {language.t("settings.extensions.plugins.hint")}
          </span>
          <Show when={managedDir()}>
            {(dir) => (
              <span class="text-11-regular text-v2-text-text-muted truncate" title={dir()}>
                {language.t("settings.extensions.plugins.managedDir")}: <bdi dir="ltr">{dir()}</bdi>
              </span>
            )}
          </Show>
        </div>
        <div class="flex shrink-0 items-center gap-2">
          <Button
            size="small"
            variant="ghost-muted"
            disabled={pluginsQuery.isFetching}
            onClick={() => void pluginsQuery.refetch()}
          >
            {language.t("settings.extensions.plugins.refresh")}
          </Button>
          <Button size="small" variant="outline" icon="plus" onClick={openInstallDialog}>
            {language.t("settings.extensions.plugins.install")}
          </Button>
        </div>
      </div>

      <Show
        when={!pluginsQuery.isPending}
        fallback={<p class="text-13-regular text-v2-text-text-muted">{language.t("common.loading")}</p>}
      >
        <Show
          when={!pluginsQuery.isError}
          fallback={
            <ExtensionLoadFailed
              message={language.t("settings.extensions.plugins.loadFailed")}
              retry={language.t("common.retry")}
              onRetry={() => void pluginsQuery.refetch()}
            />
          }
        >
          <SettingsList variant="catalog">
            <Show
              when={plugins().length > 0}
              fallback={
                <div class="flex flex-col items-start gap-2.5 py-5">
                  <p class="m-0 text-13-regular text-v2-text-text-muted">
                    {language.t("settings.extensions.plugins.empty")}
                  </p>
                  <p class="m-0 text-12-regular text-v2-text-text-muted">
                    {language.t("settings.extensions.plugins.emptyHint")}
                  </p>
                  <Button size="small" variant="outline" icon="plus" onClick={openInstallDialog}>
                    {language.t("settings.extensions.plugins.install")}
                  </Button>
                </div>
              }
            >
              <For each={plugins()}>
                {(item) => {
                  const isOpen = () => expanded[item.id] === true
                  const counts = () => {
                    const parts: string[] = []
                    if (item.skills.length > 0) {
                      parts.push(language.t("settings.extensions.plugins.counts.skills", { count: item.skills.length }))
                    }
                    if (item.mcpServers.length > 0) {
                      parts.push(
                        language.t("settings.extensions.plugins.counts.mcps", { count: item.mcpServers.length }),
                      )
                    }
                    if (item.hookCount > 0) {
                      parts.push(language.t("settings.extensions.plugins.counts.hooks", { count: item.hookCount }))
                    }
                    if (item.commands.length > 0) {
                      parts.push(
                        language.t("settings.extensions.plugins.counts.commands", { count: item.commands.length }),
                      )
                    }
                    return parts.join(" · ")
                  }

                  return (
                    <div class="flex flex-col border-b border-v2-border-border-muted last:border-b-0">
                      <div
                        class="settings-extension-row settings-mcp-row border-b-0"
                        data-status={pluginDotStatus(item)}
                      >
                        <div class="settings-extension-lead">
                          <span class="settings-mcp-status">
                            <span class="mcp-status-dot" data-status={pluginDotStatus(item)} aria-hidden="true" />
                          </span>
                          <div class="flex min-w-0 flex-1 flex-col gap-1">
                            <div class="flex flex-wrap items-center gap-1.5">
                              <span class="settings-extension-name truncate">{item.displayName || item.name}</span>
                              <Show when={item.version}>
                                {(ver) => <span class="text-11-regular text-v2-text-text-muted">v{ver()}</span>}
                              </Show>
                              <Badge variant="subtle">{language.t(formatLabelKeys[item.format])}</Badge>
                              <Badge variant={item.scope === "project" ? "accent" : "neutral"}>
                                {language.t(scopeLabelKeys[item.scope])}
                              </Badge>
                              <Badge variant="neutral">{language.t(originLabelKeys[item.origin])}</Badge>
                            </div>
                            <Show when={item.description}>
                              {(desc) => <span class="text-12-regular text-v2-text-text-muted truncate">{desc()}</span>}
                            </Show>
                            <Show when={counts()}>
                              {(summary) => (
                                <span class="text-11-regular text-v2-text-text-muted">{summary()}</span>
                              )}
                            </Show>
                            <Show when={item.requiresExplicitEnable && !item.enabled}>
                              <span class="text-11-regular text-v2-state-fg-warning">
                                {language.t("settings.extensions.plugins.explicitEnableNote")}
                              </span>
                            </Show>
                          </div>
                        </div>

                        <div class="settings-extension-trailing items-center gap-2">
                          <Button size="small" variant="ghost-muted" onClick={() => toggleDetails(item.id)}>
                            {language.t(
                              isOpen()
                                ? "settings.extensions.plugins.hideDetails"
                                : "settings.extensions.plugins.details",
                            )}
                          </Button>
                          <Show when={item.removable}>
                            <IconButton
                              icon="trash"
                              variant="ghost"
                              aria-label={language.t("settings.extensions.plugins.remove.action")}
                              onClick={() => openRemoveDialog(item)}
                            />
                          </Show>
                          <Switch
                            checked={item.enabled}
                            disabled={pending[item.id] === true}
                            hideLabel
                            onChange={(enabled) => toggleMutation.mutate({ pluginID: item.id, enabled })}
                          >
                            {item.name}
                          </Switch>
                        </div>
                      </div>

                      <Show when={isOpen()}>
                        <div class="flex flex-col gap-1.5 px-6 pb-3 text-11-regular text-v2-text-text-muted">
                          <div class="truncate" title={item.rootDir}>
                            <span class="text-v2-text-text-muted">
                              {language.t("settings.extensions.plugins.detail.root")}:{" "}
                            </span>
                            <bdi dir="ltr">{item.rootDir}</bdi>
                          </div>
                          <div class="truncate" title={item.manifestPath}>
                            <span class="text-v2-text-text-muted">
                              {language.t("settings.extensions.plugins.detail.manifest")}:{" "}
                            </span>
                            <bdi dir="ltr">{item.manifestPath}</bdi>
                          </div>
                          <Show when={item.skills.length > 0}>
                            <div>
                              <span class="text-v2-text-text-muted">
                                {language.t("settings.extensions.plugins.detail.skills")}:{" "}
                              </span>
                              <bdi dir="ltr">{item.skills.join(", ")}</bdi>
                            </div>
                          </Show>
                          <Show when={item.commands.length > 0}>
                            <div>
                              <span class="text-v2-text-text-muted">
                                {language.t("settings.extensions.plugins.detail.commands")}:{" "}
                              </span>
                              <bdi dir="ltr">{item.commands.map((c) => `/${c}`).join(", ")}</bdi>
                            </div>
                          </Show>
                          <Show when={item.mcpServers.length > 0}>
                            <div>
                              <span class="text-v2-text-text-muted">
                                {language.t("settings.extensions.plugins.detail.mcps")}:{" "}
                              </span>
                              <bdi dir="ltr">{item.mcpServers.join(", ")}</bdi>
                            </div>
                          </Show>
                          <Show when={(item.problems?.length ?? 0) > 0}>
                            <div class="flex flex-col gap-0.5 text-v2-state-fg-warning">
                              <span>{language.t("settings.extensions.plugins.detail.problems")}:</span>
                              <For each={item.problems ?? []}>{(warn) => <span>• {warn}</span>}</For>
                            </div>
                          </Show>
                        </div>
                      </Show>
                    </div>
                  )
                }}
              </For>
            </Show>
          </SettingsList>
        </Show>
      </Show>
    </div>
  )
}

function DialogAgentPluginInstall(props: { directory?: string; onInstalled: () => void }) {
  const dialog = useDialog()
  const language = useLanguage()
  const serverSdk = useServerSDK()

  const [source, setSource] = createSignal("")
  const [overwrite, setOverwrite] = createSignal(false)
  const [inspected, setInspected] = createSignal<AgentPluginInspectData | undefined>(undefined)
  const [errorText, setErrorText] = createSignal("")

  const inspectMutation = useMutation(() => ({
    mutationFn: (src: string) => serverSdk.api.plugin.inspect({ source: src }),
    onMutate: () => {
      setErrorText("")
      setInspected(undefined)
    },
    onSuccess: (data) => {
      setInspected(data)
    },
    onError: (error: unknown) => {
      setErrorText(formatServerError(error, language.t))
    },
  }))

  const installMutation = useMutation(() => ({
    mutationFn: (input: { source: string; pluginName?: string; overwrite: boolean }) =>
      serverSdk.api.plugin.install({
        source: input.source,
        pluginName: input.pluginName,
        overwrite: input.overwrite,
        location: props.directory ? { directory: props.directory } : undefined,
      }),
    onMutate: () => {
      setErrorText("")
    },
    onSuccess: (installed) => {
      showToast({
        title: language.t("settings.extensions.plugins.installed", { name: installed.displayName || installed.name }),
      })
      props.onInstalled()
      dialog.close()
    },
    onError: (error: unknown) => {
      setErrorText(formatServerError(error, language.t))
    },
  }))

  const trimmedSource = () => source().trim()

  const runInspect = () => {
    const src = trimmedSource()
    if (!src) return
    inspectMutation.mutate(src)
  }

  const runInstall = (pluginName?: string) => {
    const src = trimmedSource()
    if (!src) return
    installMutation.mutate({ source: src, pluginName, overwrite: overwrite() })
  }

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("settings.extensions.plugins.installDialog.title")}
          description={language.t("settings.extensions.plugins.installDialog.description")}
        />
      </DialogHeader>
      <DialogBody>
        <div class="flex flex-col gap-4 px-5 py-4">
          <Field class="min-w-0">
            <Field.Label>{language.t("settings.extensions.plugins.installDialog.sourceLabel")}</Field.Label>
            <div class="flex items-center gap-2">
              <div class="min-w-0 flex-1">
                <TextInput
                  value={source()}
                  placeholder={language.t("settings.extensions.plugins.installDialog.sourcePlaceholder")}
                  onInput={(e) => setSource(e.currentTarget.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault()
                      runInspect()
                    }
                  }}
                />
              </div>
              <Button
                type="button"
                variant="outline"
                disabled={!trimmedSource() || inspectMutation.isPending || installMutation.isPending}
                onClick={runInspect}
              >
                {language.t(
                  inspectMutation.isPending
                    ? "settings.extensions.plugins.installDialog.inspecting"
                    : "settings.extensions.plugins.installDialog.inspect",
                )}
              </Button>
            </div>
          </Field>

          <label class="flex cursor-pointer items-center gap-2 text-12-regular text-v2-text-text-muted">
            <Switch checked={overwrite()} onChange={setOverwrite}>
              {language.t("settings.extensions.plugins.installDialog.overwrite")}
            </Switch>
          </label>

          <Show when={errorText()}>
            {(msg) => <div class="text-12-regular text-v2-state-fg-danger">{msg()}</div>}
          </Show>

          <Show when={inspected()}>
            {(data) => (
              <div class="flex flex-col gap-2 rounded-md border border-v2-border-border-muted p-3">
                <Show when={data().kind === "plugin" && data().plugin}>
                  {(plugin) => (
                    <div class="flex flex-col gap-1.5">
                      <div class="flex flex-wrap items-center gap-1.5">
                        <span class="text-13-medium text-v2-text-text-base">
                          {plugin().displayName || plugin().name}
                        </span>
                        <Show when={plugin().version}>
                          {(ver) => <span class="text-11-regular text-v2-text-text-muted">v{ver()}</span>}
                        </Show>
                        <Badge variant="subtle">{language.t(formatLabelKeys[plugin().format])}</Badge>
                      </div>
                      <Show when={plugin().description}>
                        {(desc) => <p class="m-0 text-12-regular text-v2-text-text-muted">{desc()}</p>}
                      </Show>
                      <div class="text-11-regular text-v2-text-text-muted">
                        {[
                          language.t("settings.extensions.plugins.counts.skills", { count: plugin().skills.length }),
                          language.t("settings.extensions.plugins.counts.mcps", { count: plugin().mcpServers.length }),
                          language.t("settings.extensions.plugins.counts.hooks", { count: plugin().hookCount }),
                          language.t("settings.extensions.plugins.counts.commands", {
                            count: plugin().commands.length,
                          }),
                        ].join(" · ")}
                      </div>
                    </div>
                  )}
                </Show>

                <Show when={data().kind === "marketplace"}>
                  <div class="flex flex-col gap-2">
                    <div class="text-13-medium text-v2-text-text-base">
                      {language.t("settings.extensions.plugins.installDialog.marketplaceTitle", {
                        name: data().marketplaceName || data().source,
                        count: data().plugins.length,
                      })}
                    </div>
                    <Show when={data().marketplaceDescription}>
                      {(desc) => <p class="m-0 text-12-regular text-v2-text-text-muted">{desc()}</p>}
                    </Show>
                    <div class="flex max-h-60 flex-col gap-1.5 overflow-y-auto">
                      <For each={data().plugins}>
                        {(entry: AgentPluginMarketplaceItem) => (
                          <div class="flex items-center justify-between gap-3 rounded border border-v2-border-border-muted px-2.5 py-2">
                            <div class="flex min-w-0 flex-1 flex-col gap-0.5">
                              <div class="flex items-center gap-1.5">
                                <span class="text-12-medium text-v2-text-text-base truncate">
                                  {entry.displayName || entry.name}
                                </span>
                                <Show when={entry.version}>
                                  {(ver) => <span class="text-11-regular text-v2-text-text-muted">v{ver()}</span>}
                                </Show>
                              </div>
                              <Show when={entry.description}>
                                {(desc) => (
                                  <span class="text-11-regular text-v2-text-text-muted truncate">{desc()}</span>
                                )}
                              </Show>
                            </div>
                            <Button
                              size="small"
                              variant="outline"
                              disabled={installMutation.isPending}
                              onClick={() => runInstall(entry.name)}
                            >
                              {language.t("settings.extensions.plugins.installDialog.installNow")}
                            </Button>
                          </div>
                        )}
                      </For>
                    </div>
                  </div>
                </Show>
              </div>
            )}
          </Show>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button type="button" variant="neutral" onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Show when={!inspected() || inspected()?.kind === "plugin"}>
          <Button
            type="button"
            variant="contrast"
            disabled={!trimmedSource() || installMutation.isPending || inspectMutation.isPending}
            onClick={() => runInstall()}
          >
            {language.t(
              installMutation.isPending
                ? "settings.extensions.plugins.installDialog.installing"
                : "settings.extensions.plugins.installDialog.installNow",
            )}
          </Button>
        </Show>
      </DialogFooter>
    </Dialog>
  )
}

function DialogAgentPluginRemove(props: { plugin: AgentPluginInfo; directory?: string; onRemoved: () => void }) {
  const dialog = useDialog()
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const [failed, setFailed] = createSignal("")

  const removeMutation = useMutation(() => ({
    mutationFn: () =>
      serverSdk.api.plugin.remove({
        pluginID: props.plugin.id,
        location: props.directory ? { directory: props.directory } : undefined,
      }),
    onSuccess: () => {
      showToast({
        title: language.t("settings.extensions.plugins.removed", {
          name: props.plugin.displayName || props.plugin.name,
        }),
      })
      props.onRemoved()
      dialog.close()
    },
    onError: (error: unknown) => {
      setFailed(formatServerError(error, language.t))
    },
  }))

  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("settings.extensions.plugins.remove.title", {
            name: props.plugin.displayName || props.plugin.name,
          })}
          description={
            <div class="flex flex-col gap-2">
              <div>{language.t("settings.extensions.plugins.remove.confirmation")}</div>
              <Show when={failed()}>
                <div class="text-11-regular text-v2-state-fg-danger">{failed()}</div>
              </Show>
            </div>
          }
        />
      </DialogHeader>
      <DialogFooter>
        <Button type="button" variant="neutral" autofocus onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button
          type="button"
          variant="danger"
          disabled={dialog.closing || removeMutation.isPending}
          onClick={() => removeMutation.mutate()}
        >
          {language.t("settings.extensions.plugins.remove.action")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
