import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { showToast } from "@/shell/notifications/toast"
import { useProviders } from "@/providers/catalog/providers"
import { createSignal, type Component, For, type JSX, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { formatServerError } from "@/runtime/server/errors"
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
        displayName: row.name && row.name !== row.slug ? row.name : "",
        type: row.type ?? row.package ?? "openai",
        baseURL: row.baseURL ?? "",
        hasAPIKey: Boolean(row.hasAPIKey || row.apiKey),
        balance: row.balance,
        hasBalanceToken: row.hasBalanceToken,
        defaultModel: row.defaultModel ?? "",
        wireAPI: row.wireAPI ?? "chat",
        headers: row.headers ?? {},
        models: (row.models ?? []).map((model) => ({
          id: model.id,
          name: model.name ?? model.id,
          context_window: model.context_window,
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
    void dialog.show(() => (
      <AddProviderDialog onDone={() => void refreshAfterSave()} onViewModels={props.onSelectProvider} />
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
                <div class="flex flex-col items-start gap-2.5 px-4 py-5">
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
                  return (
                    <div class="settings-provider-row group">
                      <div class="settings-provider-lead">
                        <ProviderModelIcon provider={item} class="settings-provider-icon shrink-0" />
                        <span class="settings-provider-name truncate">{item.name}</span>
                        <Show when={count() > 0}>
                          <Badge variant="subtle">
                            {language.t("settings.providers.custom.modelCount", { count: count() })}
                          </Badge>
                        </Show>
                      </div>
                      <div class="flex flex-wrap items-center justify-end gap-1">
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
