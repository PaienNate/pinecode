import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { showToast } from "@/shell/notifications/toast"
import { useProviders } from "@/providers/catalog/providers"
import { createSignal, type Component, For, type JSX, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { ProviderModelIcon } from "@/providers/models/provider-group"
import { SettingsList } from "@/settings/list"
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
  const language = useLanguage()
  const providers = useProviders(() => props.directory)
  const data = useData()
  const reloadCustom = async () => {
    const ref = props.directory ? { directory: props.directory } : data.location.default()
    data.location.provider.invalidate(ref)
    data.location.model.invalidate(ref)
    await Promise.all([data.location.provider.sync(ref), data.location.model.sync(ref)])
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
        displayName: row.name,
        type: row.type ?? row.package ?? "openai",
        baseURL: row.baseURL ?? "",
        hasAPIKey: !!row.apiKey,
        balance: row.balance,
        hasBalanceToken: row.hasBalanceToken,
        defaultModel: row.defaultModel ?? "",
        wireAPI: row.wireAPI ?? "chat",
        headers: row.headers ?? {},
        models: (row.models ?? []).map((model) => ({ id: model.id, name: model.name ?? model.id, context_window: model.context_window })),
      }
      void dialog.show(() => <AddProviderDialog provider={draft} onDone={() => void refreshAfterSave()} onViewModels={props.onSelectProvider} />)
    } catch (error) {
      showToast({ variant: "error", title: language.t("settings.providers.custom.failed"), description: String(error) })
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
      showToast({ variant: "error", title: language.t("settings.providers.custom.failed"), description: String(error) })
    } finally {
      setCustomBusy(false)
    }
  }

  const openAddProvider = () => {
    void dialog.show(() => <AddProviderDialog onDone={() => void refreshAfterSave()} onViewModels={props.onSelectProvider} />)
  }

  const refreshAfterSave = () => reloadCustom().catch((error) => {
    showToast({ variant: "error", title: language.t("common.requestFailed"), description: String(error) })
  })

  return (
    <>
      <div class="settings-tab-header settings-workflow-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.providers.title")}</h2>
            <span class="settings-workflow-description">{language.t("settings.providers.description")}</span>
          </div>
          <div class="settings-tab-header-actions flex items-center gap-2">
            <Button variant="neutral" icon="plus" onClick={openAddProvider}>
              {language.t("settings.providers.custom.add")}
            </Button>
            {props.headerAction}
          </div>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned settings-providers">
        <div class="settings-section" data-component="connected-providers-section">
          <h3 class="settings-section-title">{language.t("settings.providers.section.connected")}</h3>
          <SettingsList variant="catalog">
            <Show
              when={providers.connected().length > 0}
              fallback={<div class="settings-provider-empty">{language.t("settings.providers.connected.empty")}</div>}
            >
              <For each={providers.connected()}>
                {(item) => (
                  <div class="settings-provider-row group">
                    <div class="settings-provider-lead">
                      <ProviderModelIcon provider={item} class="settings-provider-icon shrink-0" />
                      <span class="settings-provider-name truncate">{item.name}</span>
                    </div>
                  <div class="flex flex-wrap items-center justify-end gap-1">
                    <Show when={props.onSelectProvider}>
                      <Button size="normal" variant="ghost-muted" onClick={() => props.onSelectProvider?.(item.id)}>
                        {language.t("settings.providers.custom.viewModels")}
                      </Button>
                    </Show>
                    <Button size="normal" variant="ghost-muted" disabled={customBusy()} onClick={() => void openEdit(item)}>
                      {language.t("settings.providers.custom.edit")}
                    </Button>
                    <Button size="normal" variant="ghost-muted" disabled={customBusy()} onClick={() => void dialog.push(() => (
                      <DialogConfirmProviderRemoval
                        title={language.t("settings.providers.custom.confirmRemove", { provider: item.name })}
                        description={language.t("settings.providers.custom.removeDescription")}
                        action={language.t("settings.providers.custom.remove")}
                        onConfirm={() => void removeCustom(item.id)}
                      />
                    ))}>
                      {language.t("settings.providers.custom.remove")}
                    </Button>
                  </div>
                  </div>
                )}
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
      <DialogHeader hideClose>
        <DialogTitleGroup title={props.title} description={props.description} />
      </DialogHeader>
      <DialogFooter>
        <Button variant="ghost" autofocus disabled={dialog.closing} onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button variant="danger" disabled={dialog.closing} onClick={confirm}>
          {props.action}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
