import type { ProviderAcpRuntimeStatus } from "@opencode/client/promise"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Tooltip } from "@opencode/ui/tooltip"
import { showToast } from "@/shell/notifications/toast"
import { useProviders } from "@/providers/catalog/providers"
import { createEffect, createMemo, createSignal, type Component, For, type JSX, onCleanup, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { formatServerError } from "@/runtime/server/errors"
import { ProviderModelIcon } from "@/providers/models/provider-group"
import { SettingsList } from "@/settings/list"
import { ACPSessionsDialog } from "./acp-sessions-dialog"
import { AddProviderDialog, type ProviderDraft } from "./add-dialog"
import "@/settings/settings.css"

export const SettingsProviders: Component<{
  directory: string | undefined
  onSelectProvider?: (providerID: string) => void
  headerAction?: JSX.Element
}> = (props) => {
  const dialog = useDialog()
  const serverSdk = useServerSDK()
  const customAPI = serverSdk.api
  const [customBusy, setCustomBusy] = createSignal(false)
  const [acpStatuses, setAcpStatuses] = createSignal<ProviderAcpRuntimeStatus[]>([])
  const [restartingID, setRestartingID] = createSignal<string>()
  const language = useLanguage()
  const providers = useProviders(() => props.directory)
  const data = useData()

  const loadACPStatus = async (signal?: AbortSignal) => {
    try {
      const res = await customAPI.provider.acp.status({ directory: props.directory }, signal ? { signal } : undefined)
      if (!signal?.aborted) setAcpStatuses(res?.data ?? [])
    } catch {
      // Ignore if server does not expose ACP runtime status.
    }
  }

  createEffect(() => {
    void props.directory
    void providers.connected().length
    const abort = new AbortController()
    onCleanup(() => abort.abort())
    void loadACPStatus(abort.signal)
  })

  const acpStatusByID = createMemo(() => {
    const map = new Map<string, ProviderAcpRuntimeStatus>()
    for (const s of acpStatuses()) map.set(s.providerID, s)
    return map
  })

  const restartACP = async (providerID: string) => {
    if (restartingID()) return
    setRestartingID(providerID)
    try {
      const res = await customAPI.provider.acp.restart({ providerID })
      await loadACPStatus()
      showToast({
        variant: "success",
        title:
          (res?.restarted ?? 0) > 0
            ? language.t("settings.providers.acp.restarted")
            : language.t("settings.providers.acp.restartIdle"),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setRestartingID(undefined)
    }
  }

  const reloadCustom = async () => {
    const ref = props.directory ? { directory: props.directory } : data.location.default()
    data.location.provider.invalidate(ref)
    data.location.model.invalidate(ref)
    await Promise.all([data.location.provider.sync(ref), data.location.model.sync(ref), loadACPStatus()])
  }

  // Editing reads the stored row back through the contract: the provider list a
  // screen renders carries only what it shows, and the dialog needs the
  // credentials, the adapter and the models the row keeps.
  const openEdit = async (provider: { id: string }) => {
    setCustomBusy(true)
    try {
      const rows = (await customAPI.provider.list())?.data ?? []
      const row = rows.find((entry) => entry.id === provider.id)
      if (!row) throw new Error(language.t("settings.providers.custom.unavailable"))
      const draft: ProviderDraft = {
        id: row.id,
        name: row.slug ?? row.name,
        displayName: row.name && row.name !== row.slug ? row.name : "",
        type: row.type ?? row.package ?? "openai",
        mode: row.mode ?? "",
        region: row.region ?? "",
        kimiIdentity: row.kimiIdentity ?? "",
        baseURL: row.baseURL ?? "",
        hasAPIKey: Boolean(row.hasAPIKey || row.apiKey),
        apiKeyCommand: row.apiKeyCommand ?? "",
        userAgent: row.userAgent ?? "",
        clientPreset: row.clientPreset ?? "",
        proxy: row.proxy ?? "",
        timeoutMS: row.timeoutMS,
        acp: row.acp,
        balance: row.balance,
        hasBalanceToken: row.hasBalanceToken,
        defaultModel: row.defaultModel ?? "",
        wireAPI: row.wireAPI ?? "chat",
        headers: row.headers ?? {},
        models: (row.models ?? []).map((model) => ({
          id: model.id,
          name: model.name ?? model.id,
          context_window: model.context_window,
          reasoning_levels: model.reasoning_levels,
          default_reasoning: model.default_reasoning,
          benchmark: model.benchmark,
          plan: model.plan,
        })),
      }
      void dialog.show(() => (
        <AddProviderDialog
          provider={draft}
          onDone={() => void refreshAfterSave()}
          onViewModels={props.onSelectProvider}
        />
      ))
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("settings.providers.custom.failed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setCustomBusy(false)
    }
  }

  const removeCustom = async (providerID: string) => {
    setCustomBusy(true)
    try {
      await customAPI.provider.remove({ providerID })
      await reloadCustom()
      showToast({ variant: "success", title: language.t("settings.providers.custom.removed") })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("settings.providers.custom.failed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setCustomBusy(false)
    }
  }

  const openAddProvider = () => {
    const ref = props.directory ? { directory: props.directory } : data.location.default()
    const existingSlugs = (data.location.provider.list(ref) ?? [])
      .map((entry) => entry.slug ?? entry.name)
      .filter((s): s is string => Boolean(s))
    void dialog.show(() => (
      <AddProviderDialog
        existingSlugs={existingSlugs}
        onDone={() => void refreshAfterSave()}
        onViewModels={props.onSelectProvider}
      />
    ))
  }

  const refreshAfterSave = () =>
    reloadCustom().catch((error) => {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    })

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.providers.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.providers.description")}</p>
          </div>
          <div class="settings-tab-header-actions flex items-center gap-2">
            {props.headerAction}
            <Button size="small" variant="submit" icon="plus" onClick={openAddProvider}>
              {language.t("settings.providers.custom.add")}
            </Button>
          </div>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned settings-providers">
        <div class="settings-section" data-component="connected-providers-section">
          <h3 class="settings-section-title">{language.t("settings.providers.section.connected")}</h3>
          <SettingsList variant="catalog">
            <Show
              when={providers.connected().length > 0}
              fallback={
                <div class="flex flex-col items-start gap-2.5 py-5">
                  <div class="text-13-regular text-v2-text-text-muted">
                    {language.t("settings.providers.connected.empty")}
                  </div>
                  <Button size="small" variant="outline" icon="plus" onClick={openAddProvider}>
                    {language.t("settings.providers.custom.add")}
                  </Button>
                </div>
              }
            >
              <For each={providers.connected()}>
                {(item) => {
                  const count = () => Object.keys(item.models ?? {}).length
                  const acp = () => acpStatusByID().get(item.id)
                  const acpTooltip = () => {
                    const st = acp()
                    if (!st) return ""
                    const parts: string[] = []
                    if (st.agentName) parts.push([st.agentName, st.agentVersion].filter(Boolean).join(" "))
                    if (st.running) parts.push(language.t("settings.providers.acp.sessions", { count: st.activeSessions }))
                    if (st.mcpServers.length > 0)
                      parts.push(
                        `${language.t("settings.providers.acp.mcpCount", { count: st.mcpServers.length })}: ${st.mcpServers.join(", ")}`,
                      )
                    return parts.join(" · ")
                  }
                  return (
                    <div class="settings-provider-row group">
                      <div class="settings-provider-lead">
                        <ProviderModelIcon provider={item} class="settings-provider-icon shrink-0" />
                        <span class="settings-provider-name truncate">{item.name}</span>
                        <Show when={item.canonical}>
                          <Badge variant="subtle">{item.canonical}</Badge>
                        </Show>
                        <Show when={count() > 0}>
                          <Badge variant="subtle">
                            {language.t("settings.providers.custom.modelCount", { count: count() })}
                          </Badge>
                        </Show>
                        <Show when={acp()}>
                          {(st) => (
                            <>
                              <Tooltip placement="top" value={acpTooltip() || undefined} inactive={!acpTooltip()}>
                                <Badge variant={st().running ? "accent" : "subtle"}>
                                  {st().running && st().pid
                                    ? language.t("settings.providers.acp.running", { pid: st().pid ?? 0 })
                                    : language.t("settings.providers.acp.idle")}
                                </Badge>
                              </Tooltip>
                              <Show when={st().tier}>
                                {(tier) => <Badge variant="subtle">{tier()}</Badge>}
                              </Show>
                            </>
                          )}
                        </Show>
                      </div>
                      <div class="flex w-full flex-wrap items-center justify-start gap-1 sm:w-auto sm:justify-end">
                        <Show when={acp()}>
                          <Button
                            size="small"
                            variant="ghost-muted"
                            disabled={customBusy()}
                            onClick={() =>
                              void dialog.show(() => (
                                <ACPSessionsDialog
                                  providerID={item.id}
                                  providerName={item.name}
                                  directory={props.directory}
                                />
                              ))
                            }
                          >
                            {language.t("settings.providers.acp.externalSessions.button")}
                          </Button>
                          <Button
                            size="small"
                            variant="ghost-muted"
                            disabled={customBusy() || restartingID() === item.id}
                            onClick={() => void restartACP(item.id)}
                          >
                            {language.t("settings.providers.acp.restart")}
                          </Button>
                        </Show>
                        <Show when={props.onSelectProvider}>
                          <Button size="small" variant="ghost-muted" onClick={() => props.onSelectProvider?.(item.id)}>
                            {language.t("settings.providers.custom.viewModels")}
                          </Button>
                        </Show>
                        <Button
                          size="small"
                          variant="ghost-muted"
                          disabled={customBusy()}
                          onClick={() => void openEdit(item)}
                        >
                          {language.t("settings.providers.custom.edit")}
                        </Button>
                        <Button
                          size="small"
                          variant="ghost-danger"
                          disabled={customBusy()}
                          onClick={() =>
                            void dialog.push(() => (
                              <DialogConfirmProviderRemoval
                                title={language.t("settings.providers.custom.confirmRemove", { provider: item.name })}
                                description={language.t("settings.providers.custom.removeDescription")}
                                action={language.t("settings.providers.custom.remove")}
                                onConfirm={() => void removeCustom(item.id)}
                              />
                            ))
                          }
                        >
                          {language.t("settings.providers.custom.remove")}
                        </Button>
                      </div>
                    </div>
                  )
                }}
              </For>
            </Show>
          </SettingsList>
        </div>
      </div>
    </>
  )
}

// The row leaves the list as soon as the removal starts, so the dialog closes before the request settles.
function DialogConfirmProviderRemoval(props: {
  title: string
  description: string
  action: string
  onConfirm: () => void
}) {
  const dialog = useDialog()
  const language = useLanguage()

  const confirm = () => {
    if (dialog.closing) return
    dialog.close()
    props.onConfirm()
  }

  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitleGroup title={props.title} description={props.description} />
      </DialogHeader>
      <DialogFooter>
        <Button variant="neutral" autofocus disabled={dialog.closing} onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button variant="danger" disabled={dialog.closing} onClick={confirm}>
          {props.action}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
