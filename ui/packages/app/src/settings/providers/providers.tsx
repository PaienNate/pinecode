import { Button } from "@opencode/ui/button"
import { Badge } from "@opencode/ui/badge"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Menu } from "@opencode/ui/menu"
import { OpenCodeLogo } from "@/providers/opencode-logo"
import { showToast } from "@/shell/notifications/toast"
import { useProviders } from "@/providers/catalog/providers"
import { consoleProviderGroup } from "@/providers/catalog/console"
import { useIntegrations } from "@/providers/catalog/integrations"
import { createEffect, createMemo, createSignal, on, untrack, type Component, For, type JSX, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { CONSOLE_INTEGRATION } from "@/providers/connect/dialog-machine"
import { DialogConnectProvider, useProviderConnectController } from "@/providers/connect/dialog"
import { ProviderModelIcon } from "@/providers/models/provider-group"
import { SettingsList } from "@/settings/list"
import { AddProviderDialog, type ProviderDraft } from "./add-dialog"
import { activeProviderAccount, providerAccounts, type ProviderAccount } from "./accounts"
import { AccountNameInput } from "./account-name"
import { useProviderAccountActions } from "./account-actions"
import {
  availableProviders,
  connectedProviders,
  createSettingsProvidersState,
  providerAccountView,
  transitionSettingsProviders,
  type SettingsProvidersEffect,
  type SettingsProvidersEvent,
} from "./machine"
import "@/settings/settings.css"

type ProviderSource = "env" | "api" | "account" | "config" | "custom"

type ProviderItem = ReturnType<ReturnType<typeof useProviders>["connected"]>[number]

export const SettingsProviders: Component<{
  directory: string | undefined
  onSelectProvider?: (providerID: string) => void
  headerAction?: JSX.Element
}> = (props) => {
  const dialog = useDialog()
  const serverSdk = useServerSDK()
  const customAPI = serverSdk.api
  const [customBusy, setCustomBusy] = createSignal(false)
  // Providers this server stores, reloaded after every change made here.
  // Refresh the catalogue the list renders from (the hook the page already uses).
  const reloadCustom = () => serverAccountRefresh().catch(() => undefined)

  // Declared as a function so it can reference the actions created further down.
  function serverAccountRefresh() {
    return accountActions.refresh()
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
      void dialog.show(() => <AddProviderDialog provider={draft} onDone={() => void reloadCustom()} onViewModels={props.onSelectProvider} />)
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

  const language = useLanguage()
  const providers = useProviders(() => props.directory)
  const integrations = useIntegrations(() => props.directory)
  const providerConnect = useProviderConnectController()
  const accountActions = useProviderAccountActions(() => props.directory)

  const [consoleExpanded, setConsoleExpanded] = createSignal(false)
  const [pageState, setPageState] = createSignal(createSettingsProvidersState<ProviderItem>())
  const accountView = createMemo(() => providerAccountView(pageState()))

  const dispatch = (event: SettingsProvidersEvent<ProviderItem>) => {
    const result = transitionSettingsProviders(untrack(pageState), event)
    setPageState(result.state)
    result.effects.forEach(
      (effect) => void Promise.try(() => run(effect)).catch((cause: unknown) => console.error(cause)),
    )
  }

  // Results that arrive after Settings closes still report through a toast, as the user asked for the change.
  const run = (effect: SettingsProvidersEffect) => {
    if (effect.type === "dialog.open") {
      providerConnect.select(effect.provider)
      void dialog.show(
        () => (
          <DialogConnectProvider
            directory={props.directory}
            defaultLocation={props.directory === undefined}
            controller={providerConnect}
            onConnected={(providerID) => dispatch({ type: "provider.reconnected", providerID })}
          />
        ),
        () => dispatch({ type: "dialog.closed", attempt: effect.attempt }),
      )

      return
    }

    if (effect.type === "catalog.refresh") {
      void accountActions
        .refresh()
        .catch(() => undefined)
        .finally(() => dispatch({ type: "dialog.refresh.settled", attempt: effect.attempt }))

      return
    }

    // The actions toast their own request failures; anything else they throw still settles the menus.
    if (effect.type === "account.activate.run" || effect.type === "account.remove.run") {
      const input = { integrationID: effect.integrationID, provider: effect.providerName, account: effect.account }
      void Promise.try(() =>
        effect.type === "account.activate.run"
          ? accountActions.activate(input)
          : accountActions.remove({ ...input, final: effect.final }),
      )
        .catch((error) =>
          showToast({ title: language.t("common.requestFailed"), description: formatServerError(error, language.t) }),
        )
        .finally(() => dispatch({ type: "account.settled", attempt: effect.attempt }))

      return
    }

    if (effect.type === "disconnect.run") {
      void serverSdk.api.integration
        .get({
          integrationID: effect.integrationID,
          location: props.directory ? { directory: props.directory } : undefined,
        })
        .then(async (integration) => {
          const credentials = integration.data?.connections.filter((item) => item.type === "credential") ?? []

          if (credentials.length === 0) {
            dispatch({ type: "disconnect.failed", attempt: effect.attempt, reason: { kind: "no-credentials" } })

            return
          }

          await Promise.all(
            credentials.map((credential) => serverSdk.api.credential.remove({ credentialID: credential.id })),
          )
          dispatch({ type: "disconnect.succeeded", attempt: effect.attempt })
        })
        .catch((error) =>
          dispatch({ type: "disconnect.failed", attempt: effect.attempt, reason: { kind: "request", error } }),
        )

      return
    }

    if (effect.type === "toast.disconnected") {
      showToast({
        variant: "success",
        icon: "circle-check",
        title: language.t("provider.disconnect.toast.disconnected.title", { provider: effect.providerName }),
        description: language.t("provider.disconnect.toast.disconnected.description", {
          provider: effect.providerName,
        }),
      })

      return
    }

    showToast({
      title: language.t("common.requestFailed"),
      description:
        effect.reason.kind === "no-credentials"
          ? language.t("provider.disconnect.toast.noCredentials.description", { provider: effect.providerName })
          : language.tDynamic(
              "provider.disconnect.toast.failed.description",
              formatServerError(effect.reason.error, language.t),
              { provider: effect.providerName },
            ),
    })
  }

  // Console-managed providers (`opencode-go`, `console-*`) connect through the `opencode`
  // integration, so the lookup must follow `integrationID` rather than the provider id.
  const integration = (item: ProviderItem) => {
    const id = item.integrationID ?? item.id

    return integrations.list().find((entry) => entry.id === id)
  }

  // The list stays as it was while the dialog connects, so a new sign-in that briefly drops the
  // Console workspace providers from the catalog can't flash rows behind the dialog.
  const connect = (provider?: string) => dispatch({ type: "dialog.opened", provider, catalog: untrack(available) })

  const liveAvailable = createMemo(() => {
    const connected = providers.connected()
    const managedConsole = consoleProviderGroup(connected)

    const consoleConnected = integrations
      .list()
      .find((item) => item.id === CONSOLE_INTEGRATION)
      ?.connections.some((connection) => connection.type === "credential" || connection.type === "env")

    return connected
      .filter(
        (provider) =>
          provider.id !== "opencode" ||
          managedConsole !== undefined ||
          consoleConnected ||
          Object.values(provider.models).some((model) => model.cost.input > 0),
      )
      .toSorted((a, b) => Number(b.id === "opencode-go") - Number(a.id === "opencode-go"))
  })

  const available = createMemo(() => availableProviders(pageState(), liveAvailable()))

  // Tells the machine which providers the server catalog lists, so a confirmed removal stops hiding a
  // provider once the server drops it and shows it again if it is later reconnected.
  createEffect(
    on(
      () => available().map((item) => item.id),
      (providerIDs) => dispatch({ type: "catalog.synced", providerIDs }),
    ),
  )

  const connected = createMemo(() => connectedProviders(pageState(), available()))

  const consoleGroup = createMemo(() => consoleProviderGroup(available()))

  const displayed = createMemo(() => {
    const group = consoleGroup()

    if (!group) return connected()
    const grouped = new Set(group.providers.filter((item) => item.id !== group.root.id).map((item) => item.id))

    return connected().filter((item) => !grouped.has(item.id))
  })


  // Connection state comes from the integration list like the TUI: credential
  // connections mean an API key or an account login, env connections mean detected
  // environment variables, and a connectionless integration is config-provided.
  const source = (item: ProviderItem): ProviderSource | undefined => {
    const current = integration(item)
    const credential = current?.connections.find((connection) => connection.type === "credential")

    if (credential) return credential.method === "key" ? "api" : "account"

    if (current?.connections.some((connection) => connection.type === "env")) return "env"

    if (current) return "config"

    if (!("source" in item)) return
    const value = item.source

    if (value === "env" || value === "api" || value === "config" || value === "custom") return value

    return
  }

  const type = (item: ProviderItem) => {
    const current = source(item)

    if (current === "env") return language.t("settings.providers.tag.environment")

    if (current === "api") return language.t("provider.connect.method.apiKey")

    if (current === "account") return language.t("settings.providers.tag.account")

    if (current === "config") return language.t("settings.providers.tag.config")

    if (current === "custom") return language.t("settings.providers.tag.custom")

    return language.t("settings.providers.tag.other")
  }

  const canDisconnect = (item: ProviderItem) => {
    const current = integration(item)

    if (current) return current.connections.some((connection) => connection.type === "credential")
    const currentSource = source(item)

    return currentSource !== "env" && currentSource !== "config"
  }

  const canManageAccounts = (item: ProviderItem) => providerAccounts(integration(item)).length > 0

  const activate = (provider: ProviderItem, providerName: string, account: ProviderAccount) =>
    dispatch({
      type: "account.activate.requested",
      integrationID: provider.integrationID ?? provider.id,
      providerName,
      account,
      activeCredentialID: activeProviderAccount(integration(provider))?.id,
      catalog: untrack(available),
    })

  const remove = (provider: ProviderItem, providerName: string, account: ProviderAccount) =>
    void dialog.push(() => (
      <DialogConfirmProviderRemoval
        title={language.t("settings.providers.account.remove.title", { account: account.label })}
        description={language.t(
          providerAccounts(integration(provider)).length === 1
            ? "settings.providers.account.remove.finalDescription"
            : "settings.providers.account.remove.description",
          { provider: providerName },
        )}
        action={language.t("dialog.provider.accounts.remove")}
        // The account list can change while the dialog is open, so whether this is the last one is read on confirm.
        onConfirm={() =>
          dispatch({
            type: "account.remove.requested",
            integrationID: provider.integrationID ?? provider.id,
            providerName,
            account,
            final: providerAccounts(integration(provider)).length === 1,
            catalog: untrack(available),
          })
        }
      />
    ))

  function AccountMenu(menuProps: { provider: ProviderItem; name?: string }) {
    const accounts = () => providerAccounts(integration(menuProps.provider))
    const active = () => activeProviderAccount(integration(menuProps.provider))
    const name = () => menuProps.name ?? menuProps.provider.name
    const renaming = () => accounts().find((account) => account.id === accountView().renaming)

    return (
      <Show
        when={renaming()}
        fallback={
          <AccountMenuTrigger provider={menuProps.provider} name={name()} accounts={accounts()} active={active()} />
        }
      >
        {(account) => (
          <AccountNameInput
            value={account().label}
            class="settings-provider-account-input"
            onSave={(label) => accountActions.rename(account(), label)}
            onClose={() => dispatch({ type: "account.rename.closed" })}
          />
        )}
      </Show>
    )
  }

  function AccountMenuTrigger(menuProps: {
    provider: ProviderItem
    name: string
    accounts: ProviderAccount[]
    active: ProviderAccount | undefined
  }) {
    const accounts = () => menuProps.accounts
    const active = () => menuProps.active
    const name = () => menuProps.name

    return (
      <div class="settings-provider-account-actions">
        <Menu placement="bottom-end" gutter={6}>
          <Menu.Trigger
            as={Button}
            size="normal"
            variant="ghost-muted"
            class="settings-provider-account-trigger"
            aria-label={language.t("settings.providers.account.manage", { provider: name() })}
          >
            <span>{active()?.label}</span>
            <Icon name="chevron-down" />
          </Menu.Trigger>
          <Menu.Portal>
            <Menu.Content class="settings-provider-account-menu" onEscapeKeyDown={(event) => event.stopPropagation()}>
              <Menu.Group>
                <Menu.GroupLabel>{language.t("settings.providers.account.group")}</Menu.GroupLabel>
                <Menu.RadioGroup
                  class="settings-provider-account-list"
                  value={active()?.id}
                  onChange={(credentialID) => {
                    const account = accounts().find((item) => item.id === credentialID)

                    if (account) activate(menuProps.provider, name(), account)
                  }}
                >
                  <For each={accounts()}>
                    {(account) => (
                      <Menu.RadioItem value={account.id} closeOnSelect disabled={accountView().busy}>
                        <span class="settings-provider-account-label">{account.label}</span>
                      </Menu.RadioItem>
                    )}
                  </For>
                </Menu.RadioGroup>
              </Menu.Group>
              <Menu.Separator />
              <Menu.Item disabled={accountView().busy} onSelect={() => connect(menuProps.provider.id)}>
                <Icon name="plus" class="shrink-0" />
                {language.t("settings.providers.account.add")}
              </Menu.Item>
            </Menu.Content>
          </Menu.Portal>
        </Menu>
        <Menu placement="bottom-end" gutter={6}>
          <Menu.Trigger
            as={IconButton}
            variant="ghost-muted"
            size="large"
            icon={<Icon name="outline-dots" />}
            disabled={accountView().busy || !active()}
            aria-label={language.t("dialog.provider.accounts.options", { account: active()?.label ?? "" })}
          />
          <Menu.Portal>
            <Menu.Content onCloseAutoFocus={(event) => accountView().renaming && event.preventDefault()}>
              <Menu.Item
                onSelect={() => {
                  const account = active()

                  if (account) dispatch({ type: "account.rename.started", credentialID: account.id })
                }}
              >
                {language.t("common.rename")}
              </Menu.Item>
              <Menu.Item
                onSelect={() => {
                  const account = active()

                  if (account) remove(menuProps.provider, name(), account)
                }}
              >
                {language.t("dialog.provider.accounts.remove")}
              </Menu.Item>
            </Menu.Content>
          </Menu.Portal>
        </Menu>
      </div>
    )
  }

  // Opening the add-provider dialog; the list reloads whenever it closes so a
  // provider created inside it shows up immediately.
  const openAddProvider = () => {
    void dialog.show(
      () => <AddProviderDialog onDone={() => void reloadCustom()} onViewModels={props.onSelectProvider} />,
      () => dispatch({ type: "dialog.closed", attempt: 0 }),
    )
  }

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
              when={displayed().length > 0}
              fallback={<div class="settings-provider-empty">{language.t("settings.providers.connected.empty")}</div>}
            >
              <For each={displayed()}>
                {(item) => {
                  const managedGroup = () => (consoleGroup()?.root.id === item.id ? consoleGroup() : undefined)

                  return (
                    <Show
                      when={managedGroup()}
                      fallback={
                        <div class="settings-provider-row group">
                          <div class="settings-provider-lead">
                            <ProviderModelIcon provider={item} class="settings-provider-icon shrink-0" />

                            <div class="settings-provider-main">
                              <span class="settings-provider-name truncate">{item.name}</span>
                              <Badge>{type(item)}</Badge>
                            </div>
                          </div>
                          <Show
                            when={canManageAccounts(item)}
                            fallback={
                              <Show when={!canDisconnect(item)}>
                                <span class="settings-provider-env-hint">
                                  {language.t("settings.providers.connected.environmentDescription")}
                                </span>
                              </Show>
                            }
                          >
                            <Show when={activeProviderAccount(integration(item))?.status}>
                              {(status) => (
                                <Button
                                  size="normal"
                                  variant="ghost-muted"
                                  class="text-[var(--v2-state-fg-warning)]"
                                  title={status().message}
                                  onClick={() => connect(item.id)}
                                >
                                  {language.t("dialog.provider.needsSignIn")}
                                </Button>
                              )}
                            </Show>
                            <AccountMenu provider={item} />
                          </Show>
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
                      }
                    >
                      {(group) => (
                        <div class="settings-provider-console group">
                          <div class="settings-provider-console-header">
                            <div class="settings-provider-lead">
                              <OpenCodeLogo class="settings-provider-icon size-4 shrink-0" />
                              <div class="settings-provider-console-summary">
                                <div class="settings-provider-main">
                                  <span class="settings-provider-name truncate">
                                    {language.t("provider.connect.opencode.name")}
                                  </span>
                                  <Badge>{group().workspace}</Badge>
                                </div>
                                <Show when={group().providers.length > 1}>
                                  <button
                                    type="button"
                                    class="settings-provider-console-toggle"
                                    aria-expanded={consoleExpanded()}
                                    onClick={() => setConsoleExpanded((value) => !value)}
                                  >
                                    <span>
                                      {language.plural(
                                        "settings.providers.console.available",
                                        group().providers.length,
                                        { count: group().providers.length },
                                      )}
                                    </span>
                                    <Icon
                                      name="chevron-right"
                                      classList={{
                                        "settings-provider-console-chevron": true,
                                        open: consoleExpanded(),
                                      }}
                                    />
                                  </button>
                                </Show>
                              </div>
                            </div>
                            <Show when={canManageAccounts(item)}>
                              <AccountMenu provider={item} name={language.t("provider.connect.opencode.name")} />
                            </Show>
                          </div>
                          <Show when={consoleExpanded()}>
                            <div class="settings-provider-console-list">
                              <div class="settings-provider-console-separator" aria-hidden="true" />
                              <For each={group().providers}>
                                {(provider) => (
                                  <button
                                    type="button"
                                    class="settings-provider-console-item"
                                    onClick={() => props.onSelectProvider?.(provider.id)}
                                  >
                                    <span>{provider.name.slice(group().prefix.length)}</span>
                                    <Icon
                                      name="chevron-right"
                                      class="settings-provider-console-item-chevron"
                                    />
                                  </button>
                                )}
                              </For>
                            </div>
                          </Show>
                        </div>
                      )}
                    </Show>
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
