import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Switch } from "@opencode/ui/switch"
import type { GatewayBindingInfo, GatewayChannelInfo, GatewayChannelStatusInfo } from "@opencode/client/heyapi"
import { useQuery, useQueryClient } from "@tanstack/solid-query"
import { For, Show, createSignal, onCleanup, onMount, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { showToast } from "@/shell/notifications/toast"
import { GatewayChannelDialog, type GatewayPlatformKind } from "./channel-dialog"
import { GatewayPlatformAvatar } from "./platform-badge"
import "@/settings/settings.css"
import "./gateway.css"

export function SettingsGateway(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const dialog = useDialog()
  const sdk = useServerSDK()
  const queryClient = useQueryClient()
  const gatewayAPI = sdk.api.gateway
  const t = language.t

  const [busyID, setBusyID] = createSignal<string>()

  const channelsQuery = useQuery(() => ({
    ...gatewayAPI.channel.list.queryOptions(),
    retry: false,
    refetchOnMount: "always" as const,
  }))
  const bindingsQuery = useQuery(() => ({
    ...gatewayAPI.binding.list.queryOptions(),
    retry: false,
    refetchOnMount: "always" as const,
  }))

  const channels = () => (channelsQuery.isPending ? [] : (channelsQuery.data?.data ?? []))
  const bindings = () => (bindingsQuery.isPending ? [] : (bindingsQuery.data?.data ?? []))
  const loading = () => channelsQuery.isFetching || bindingsQuery.isFetching
  const loadError = () => {
    const err = channelsQuery.error ?? bindingsQuery.error
    return err ? formatServerError(err, t) : undefined
  }
  const load = () => Promise.all([channelsQuery.refetch(), bindingsQuery.refetch()])

  const updateChannelsCache = (updater: (list: GatewayChannelInfo[]) => GatewayChannelInfo[]) => {
    queryClient.setQueryData<{ data: GatewayChannelInfo[] }>(gatewayAPI.channel.list.queryKey(), (prev) =>
      prev ? { ...prev, data: updater(prev.data ?? []) } : prev,
    )
  }

  const updateBindingsCache = (updater: (list: GatewayBindingInfo[]) => GatewayBindingInfo[]) => {
    queryClient.setQueryData<{ data: GatewayBindingInfo[] }>(gatewayAPI.binding.list.queryKey(), (prev) =>
      prev ? { ...prev, data: updater(prev.data ?? []) } : prev,
    )
  }

  onMount(() => {
    const unsub = sdk.event.listen((event) => {
      const raw = event as { type?: string; data?: Partial<GatewayChannelStatusInfo> }
      if (raw?.type !== "gateway.status.changed" || !raw.data?.channelID) return
      const next = raw.data
      updateChannelsCache((list) =>
        list.map((ch) =>
          ch.id === next.channelID
            ? {
                ...ch,
                status: {
                  ...ch.status,
                  state: (next.state as GatewayChannelStatusInfo["state"]) ?? ch.status.state,
                  lastError: next.lastError,
                  connectedAt: next.connectedAt ?? ch.status.connectedAt,
                  updatedAt: next.updatedAt ?? ch.status.updatedAt,
                  activeBindings: next.activeBindings ?? ch.status.activeBindings,
                },
              }
            : ch,
        ),
      )
    })
    onCleanup(unsub)
  })

  const platformLabel = (platform: string) => {
    if (platform === "feishu") return t("settings.gateway.platform.feishu")
    if (platform === "dingtalk") return t("settings.gateway.platform.dingtalk")
    return t("settings.gateway.platform.qqbot")
  }

  const stateLabel = (state: string) => {
    if (state === "connected") return t("settings.gateway.state.connected")
    if (state === "connecting") return t("settings.gateway.state.connecting")
    if (state === "error") return t("settings.gateway.state.error")
    return t("settings.gateway.state.stopped")
  }

  const openCreate = (initialPlatform?: GatewayPlatformKind, initialQQScan?: boolean) => {
    void dialog.show(() => (
      <GatewayChannelDialog
        initialPlatform={initialPlatform}
        initialQQScan={initialQQScan}
        onSaved={() => void load()}
      />
    ))
  }

  const openEdit = (channel: GatewayChannelInfo) => {
    void dialog.show(() => <GatewayChannelDialog channel={channel} onSaved={() => void load()} />)
  }

  const openShareQR = async (channel: GatewayChannelInfo) => {
    if (busyID()) return
    setBusyID(channel.id)
    try {
      const share = await gatewayAPI.channel.share({ channelID: channel.id })
      void dialog.show(() => (
        <Dialog fit>
          <DialogHeader>
            <DialogTitleGroup title={t("settings.gateway.shareDialog.title")} />
          </DialogHeader>
          <DialogBody>
            <div class="gateway-share-body">
              <div class="gateway-qr-panel gateway-qr-panel--center">
                <div class="gateway-qr-frame">
                  <img src={share.qrImage} alt={channel.name} />
                </div>
                <p class="m-0 text-center text-13-regular text-v2-text-text-muted">
                  {t("settings.gateway.shareDialog.description", { name: channel.name })}
                </p>
              </div>
            </div>
          </DialogBody>
          <DialogFooter>
            <Button
              variant="outline"
              icon="copy"
              onClick={() => {
                void navigator.clipboard.writeText(share.url)
                showToast({ variant: "success", title: t("settings.gateway.shareDialog.copied") })
              }}
            >
              {t("settings.gateway.shareDialog.copyLink")}
            </Button>
            <Button variant="submit" onClick={() => dialog.close()}>
              {t("common.close")}
            </Button>
          </DialogFooter>
        </Dialog>
      ))
    } catch (error) {
      showToast({
        variant: "error",
        title: t("common.requestFailed"),
        description: formatServerError(error, t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  const toggleChannel = async (channel: GatewayChannelInfo, nextEnabled: boolean) => {
    if (busyID()) return
    setBusyID(channel.id)
    try {
      const status = nextEnabled
        ? await gatewayAPI.channel.start({ channelID: channel.id })
        : await gatewayAPI.channel.stop({ channelID: channel.id })
      updateChannelsCache((list) =>
        list.map((item) => (item.id === channel.id ? { ...item, enabled: nextEnabled, status } : item)),
      )
      showToast({
        variant: "success",
        title: nextEnabled ? t("settings.gateway.toast.started") : t("settings.gateway.toast.stopped"),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: t("common.requestFailed"),
        description: formatServerError(error, t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  const testChannel = async (channel: GatewayChannelInfo) => {
    if (busyID()) return
    setBusyID(channel.id)
    try {
      const res = await gatewayAPI.channel.test({ channelID: channel.id })
      showToast({
        variant: res.ok ? "success" : "error",
        title: res.ok ? t("settings.gateway.toast.testOk") : t("settings.gateway.toast.testFailed"),
        description: res.message,
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: t("settings.gateway.toast.testFailed"),
        description: formatServerError(error, t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  const confirmDelete = (channel: GatewayChannelInfo) => {
    void dialog.push(() => (
      <Dialog fit>
        <DialogHeader>
          <DialogTitleGroup
            title={t("settings.gateway.confirmDelete.title")}
            description={t("settings.gateway.confirmDelete.body", { name: channel.name })}
          />
        </DialogHeader>
        <DialogFooter>
          <Button variant="neutral" onClick={() => dialog.close()}>
            {t("common.cancel")}
          </Button>
          <Button
            variant="danger"
            onClick={() => {
              void (async () => {
                setBusyID(channel.id)
                try {
                  await gatewayAPI.channel.delete({ channelID: channel.id })
                  showToast({ variant: "success", title: t("settings.gateway.toast.deleted") })
                  dialog.close()
                  await load()
                } catch (error) {
                  showToast({
                    variant: "error",
                    title: t("common.requestFailed"),
                    description: formatServerError(error, t),
                  })
                } finally {
                  setBusyID(undefined)
                }
              })()
            }}
          >
            {t("settings.gateway.action.delete")}
          </Button>
        </DialogFooter>
      </Dialog>
    ))
  }

  const unbind = async (binding: GatewayBindingInfo) => {
    if (busyID()) return
    setBusyID(binding.id)
    try {
      await gatewayAPI.binding.delete({ bindingID: binding.id })
      updateBindingsCache((list) => list.filter((item) => item.id !== binding.id))
      showToast({ variant: "success", title: t("settings.gateway.bindings.unbound") })
    } catch (error) {
      showToast({
        variant: "error",
        title: t("common.requestFailed"),
        description: formatServerError(error, t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  const quickStartCards: Array<{
    platform: GatewayPlatformKind
    scan?: boolean
    titleKey: "settings.gateway.platform.feishu" | "settings.gateway.platform.dingtalk" | "settings.gateway.platform.qqbot"
    descKey: "settings.gateway.platform.feishuDesc" | "settings.gateway.platform.dingtalkDesc" | "settings.gateway.platform.qqbotDesc"
  }> = [
    {
      platform: "feishu",
      titleKey: "settings.gateway.platform.feishu",
      descKey: "settings.gateway.platform.feishuDesc",
    },
    {
      platform: "dingtalk",
      titleKey: "settings.gateway.platform.dingtalk",
      descKey: "settings.gateway.platform.dingtalkDesc",
    },
    {
      platform: "qqbot",
      scan: true,
      titleKey: "settings.gateway.platform.qqbot",
      descKey: "settings.gateway.platform.qqbotDesc",
    },
  ]

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{t("settings.gateway.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.gateway.description")}</p>
          </div>
          <div class="settings-tab-header-actions flex items-center gap-2">
            {props.headerAction}
            <Button size="small" variant="outline" onClick={() => openCreate("qqbot", true)}>
              {t("settings.gateway.qqScanAdd")}
            </Button>
            <Button size="small" variant="submit" icon="plus" onClick={() => openCreate()}>
              {t("settings.gateway.add")}
            </Button>
          </div>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned settings-gateway">
        <Show when={loadError()}>
          {(err) => (
            <div role="alert" class="gateway-error-banner items-center justify-between">
              <div class="flex items-center gap-2">
                <Icon name="warning" size="small" />
                <span>{err()}</span>
              </div>
              <Button size="small" variant="outline" onClick={() => void load()}>
                {t("common.retry")}
              </Button>
            </div>
          )}
        </Show>

        <section class="settings-section">
          <div class="gateway-section-head">
            <h3 class="settings-section-title">{t("settings.gateway.section.channels")}</h3>
            <IconButton
              icon={<Icon name="refresh" size="small" />}
              size="small"
              variant="ghost-muted"
              aria-label={t("settings.gateway.refresh")}
              disabled={loading()}
              onClick={() => void load()}
            />
          </div>

          <SettingsList variant="catalog">
            <Show
              when={!loading() || channels().length > 0}
              fallback={
                <div class="flex items-center justify-center gap-2 py-8 text-13-regular text-v2-text-text-muted">
                  <Loader />
                  <span>{t("common.loading")}</span>
                </div>
              }
            >
              <Show
                when={channels().length > 0}
                fallback={
                  <div class="flex flex-col gap-3 py-4">
                    <p class="m-0 text-13-regular text-v2-text-text-muted">{t("settings.gateway.empty")}</p>
                    <div class="gateway-empty-grid">
                      <For each={quickStartCards}>
                        {(card) => (
                          <button
                            type="button"
                            class="gateway-platform-card"
                            onClick={() => openCreate(card.platform, card.scan)}
                          >
                            <div class="gateway-platform-card-head">
                              <GatewayPlatformAvatar platform={card.platform} />
                              <Icon name="plus" size="small" class="text-v2-text-text-muted" />
                            </div>
                            <div class="flex flex-col gap-0.5">
                              <span class="gateway-platform-card-title">{t(card.titleKey)}</span>
                              <span class="gateway-platform-card-desc">{t(card.descKey)}</span>
                            </div>
                          </button>
                        )}
                      </For>
                    </div>
                  </div>
                }
              >
                <For each={channels()}>
                  {(channel) => (
                    <div class="gateway-row">
                      <div class="gateway-row-top">
                        <div class="gateway-row-lead">
                          <GatewayPlatformAvatar platform={channel.platform} />
                          <div class="gateway-row-identity">
                            <div class="gateway-row-title-line">
                              <span class="gateway-row-name truncate">{channel.name}</span>
                              <Badge variant="subtle">{platformLabel(channel.platform)}</Badge>
                              <span class="gateway-status-pill" data-state={channel.status.state}>
                                <span class="gateway-status-dot" />
                                {stateLabel(channel.status.state)}
                              </span>
                            </div>
                            <div class="gateway-row-meta">
                              <span class="gateway-mono-chip">AppID: {channel.appId}</span>
                              <span>
                                {channel.permissionPolicy === "auto"
                                  ? t("settings.gateway.field.permissionPolicy.auto")
                                  : t("settings.gateway.field.permissionPolicy.ask")}
                              </span>
                              <Show when={channel.defaultDirectory}>
                                <span class="truncate" title={channel.defaultDirectory}>
                                  {channel.defaultDirectory}
                                </span>
                              </Show>
                              <Show
                                when={
                                  channel.webhookPath &&
                                  (channel.options as Record<string, unknown> | undefined)?.mode === "webhook"
                                }
                              >
                                <button
                                  type="button"
                                  class="gateway-mono-chip gateway-mono-chip--clickable"
                                  title={t("settings.gateway.action.copyWebhook")}
                                  onClick={() => {
                                    void navigator.clipboard.writeText(channel.webhookPath ?? "")
                                    showToast({ variant: "success", title: t("settings.gateway.webhookCopied") })
                                  }}
                                >
                                  <span>{channel.webhookPath}</span>
                                  <Icon name="copy" size="small" />
                                </button>
                              </Show>
                            </div>
                          </div>
                        </div>

                        <div class="gateway-row-actions">
                          <Switch
                            hideLabel
                            checked={channel.enabled}
                            disabled={busyID() === channel.id}
                            onChange={(checked) => void toggleChannel(channel, checked)}
                          >
                            {channel.name}
                          </Switch>
                          <span class="gateway-row-divider" aria-hidden="true" />
                          <Show when={channel.platform === "qqbot"}>
                            <Button
                              size="small"
                              variant="ghost-muted"
                              disabled={busyID() === channel.id}
                              onClick={() => void openShareQR(channel)}
                            >
                              {t("settings.gateway.action.shareQr")}
                            </Button>
                          </Show>
                          <Button
                            size="small"
                            variant="ghost-muted"
                            disabled={busyID() === channel.id}
                            onClick={() => void testChannel(channel)}
                          >
                            {t("settings.gateway.action.test")}
                          </Button>
                          <Button
                            size="small"
                            variant="ghost-muted"
                            disabled={busyID() === channel.id}
                            onClick={() => openEdit(channel)}
                          >
                            {t("settings.gateway.action.edit")}
                          </Button>
                          <Button
                            size="small"
                            variant="ghost-danger"
                            disabled={busyID() === channel.id}
                            onClick={() => confirmDelete(channel)}
                          >
                            {t("settings.gateway.action.delete")}
                          </Button>
                        </div>
                      </div>

                      <Show when={channel.status.lastError}>
                        <div class="gateway-error-banner">
                          <Icon name="warning" size="small" class="mt-0.5 shrink-0" />
                          <span class="min-w-0 break-all">{channel.status.lastError}</span>
                        </div>
                      </Show>
                    </div>
                  )}
                </For>
              </Show>
            </Show>
          </SettingsList>
        </section>

        <section class="settings-section">
          <div class="gateway-section-head">
            <h3 class="settings-section-title">{t("settings.gateway.section.bindings")}</h3>
            <Show when={bindings().length > 0}>
              <Badge variant="subtle">{bindings().length}</Badge>
            </Show>
          </div>
          <SettingsList variant="catalog">
            <Show
              when={bindings().length > 0}
              fallback={
                <div class="py-5 text-13-regular text-v2-text-text-muted">{t("settings.gateway.bindings.empty")}</div>
              }
            >
              <For each={bindings()}>
                {(binding) => (
                  <div class="gateway-row">
                    <div class="gateway-row-top">
                      <div class="gateway-row-lead">
                        <GatewayPlatformAvatar platform={binding.platform} />
                        <div class="gateway-row-identity">
                          <div class="gateway-row-title-line">
                            <span class="gateway-row-name truncate">{binding.chatTitle || binding.scopeKey}</span>
                            <Badge variant="subtle">{platformLabel(binding.platform)}</Badge>
                            <Show when={binding.channelName}>
                              <span class="text-12-regular text-v2-text-text-muted">{binding.channelName}</span>
                            </Show>
                          </div>
                          <div class="gateway-row-meta">
                            <span class="gateway-mono-chip">{binding.sessionID}</span>
                            <Show when={binding.directory}>
                              <span class="truncate" title={binding.directory}>
                                {binding.directory}
                              </span>
                            </Show>
                          </div>
                        </div>
                      </div>
                      <div class="gateway-row-actions">
                        <Button
                          size="small"
                          variant="ghost-muted"
                          disabled={busyID() === binding.id}
                          onClick={() => void unbind(binding)}
                        >
                          {t("settings.gateway.bindings.unbind")}
                        </Button>
                      </div>
                    </div>
                  </div>
                )}
              </For>
            </Show>
          </SettingsList>
        </section>
      </div>
    </>
  )
}
