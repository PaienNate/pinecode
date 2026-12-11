import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import type { GatewayChannelInfo, GatewayQqqrTask } from "@opencode/client/heyapi"
import { For, Show, createEffect, createMemo, createSignal, onCleanup, untrack, type Component } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { GatewayPlatformAvatar, type GatewayPlatformKind } from "./platform-badge"
import "@/settings/settings.css"
import "./gateway.css"

export type { GatewayPlatformKind }

type PermissionPolicyKind = "ask" | "auto"
type GroupPolicyKind = "mention" | "all" | "disabled"
type QQAuthMode = "qr" | "manual"

function readStringOpt(opts: Record<string, unknown> | undefined, key: string, fallback: string): string {
  const val = opts?.[key]
  return typeof val === "string" && val.trim() ? val.trim() : fallback
}

function readBoolOpt(opts: Record<string, unknown> | undefined, key: string, fallback: boolean): boolean {
  const val = opts?.[key]
  return typeof val === "boolean" ? val : fallback
}

export const GatewayChannelDialog: Component<{
  channel?: GatewayChannelInfo
  initialPlatform?: GatewayPlatformKind
  initialQQScan?: boolean
  onSaved: () => void
}> = (props) => {
  const dialog = useDialog()
  const language = useLanguage()
  const gatewayAPI = useServerSDK().api.gateway
  const t = language.t

  const initial = untrack(() => props.channel)
  const initialPlatform = untrack(() => props.initialPlatform)
  const initialQQScan = untrack(() => props.initialQQScan)
  const editing = Boolean(initial)

  const [platform, setPlatform] = createSignal<GatewayPlatformKind>(
    (initial?.platform as GatewayPlatformKind) ?? initialPlatform ?? "feishu",
  )
  const [name, setName] = createSignal(initial?.name ?? "")
  const [appId, setAppId] = createSignal(initial?.appId ?? "")
  const [appSecret, setAppSecret] = createSignal("")
  const [enabled, setEnabled] = createSignal(initial?.enabled ?? true)
  const [defaultDirectory, setDefaultDirectory] = createSignal(initial?.defaultDirectory ?? "")
  const [defaultModel, setDefaultModel] = createSignal(initial?.defaultModel ?? "")
  const [permissionPolicy, setPermissionPolicy] = createSignal<PermissionPolicyKind>(
    (initial?.permissionPolicy as PermissionPolicyKind) ?? "ask",
  )
  const [groupPolicy, setGroupPolicy] = createSignal<GroupPolicyKind>(
    (initial?.groupPolicy as GroupPolicyKind) ?? "mention",
  )
  const [allowFromText, setAllowFromText] = createSignal((initial?.allowFrom ?? ["*"]).join(", "))

  // Platform-specific options.
  const [feishuDomain, setFeishuDomain] = createSignal(readStringOpt(initial?.options, "domain", "feishu"))
  const [streamPreview, setStreamPreview] = createSignal(readBoolOpt(initial?.options, "streamPreview", true))
  const [qqMode, setQqMode] = createSignal(readStringOpt(initial?.options, "mode", "websocket"))
  const [qqSandbox, setQqSandbox] = createSignal(readBoolOpt(initial?.options, "sandbox", false))

  // QQ Official QR onboarding state.
  const [qqAuthMode, setQqAuthMode] = createSignal<QQAuthMode>(
    initialQQScan || (!editing && initialPlatform === "qqbot") ? "qr" : editing ? "manual" : "qr",
  )
  const [qrTask, setQrTask] = createSignal<GatewayQqqrTask>()
  const [qrStatus, setQrStatus] = createSignal<"idle" | "loading" | "pending" | "completed" | "expired" | "error">(
    "idle",
  )
  const [qrError, setQrError] = createSignal<string>()
  const [qqBindTaskId, setQqBindTaskId] = createSignal<string>()

  const [saving, setSaving] = createSignal(false)
  const [testing, setTesting] = createSignal(false)
  const [testResult, setTestResult] = createSignal<{ ok: boolean; message?: string }>()

  let pollTimer: ReturnType<typeof setInterval> | undefined
  let activeController: AbortController | undefined

  const stopQRPolling = () => {
    if (pollTimer !== undefined) {
      clearInterval(pollTimer)
      pollTimer = undefined
    }
    activeController?.abort()
    activeController = undefined
  }
  onCleanup(stopQRPolling)

  const startQQQRFlow = async () => {
    stopQRPolling()
    const ctrl = new AbortController()
    activeController = ctrl
    setQrStatus("loading")
    setQrError(undefined)
    setQrTask(undefined)
    setQqBindTaskId(undefined)
    try {
      const task = await gatewayAPI.qq.qr.create(undefined, { signal: ctrl.signal })
      if (ctrl.signal.aborted) return
      setQrTask(task)
      setQrStatus("pending")

      pollTimer = setInterval(() => {
        if (ctrl.signal.aborted) return
        void (async () => {
          try {
            const res = await gatewayAPI.qq.qr.poll({ taskID: task.taskID }, { signal: ctrl.signal })
            if (ctrl.signal.aborted) return
            if (res.status === "completed" && res.appId) {
              stopQRPolling()
              setQrStatus("completed")
              setQqBindTaskId(task.taskID)
              setAppId(res.appId)
              if (!name().trim()) {
                setName(`QQ 机器人 (${res.appId})`)
              }
            } else if (res.status === "expired") {
              stopQRPolling()
              setQrStatus("expired")
            }
          } catch {
            // Keep polling on transient network blips until expired or cancelled.
          }
        })()
      }, 2000)
    } catch (error) {
      if (!ctrl.signal.aborted) {
        setQrStatus("error")
        setQrError(formatServerError(error, t))
      }
    }
  }

  createEffect(() => {
    const isQQ = platform() === "qqbot"
    const isQR = qqAuthMode() === "qr"
    if (isQQ && isQR && qrStatus() === "idle") {
      void startQQQRFlow()
    } else if (!isQQ || !isQR) {
      stopQRPolling()
    }
  })

  const platformCards = createMemo(() => [
    {
      value: "feishu" as const,
      label: t("settings.gateway.platform.feishu"),
      desc: t("settings.gateway.platform.feishuDesc"),
    },
    {
      value: "dingtalk" as const,
      label: t("settings.gateway.platform.dingtalk"),
      desc: t("settings.gateway.platform.dingtalkDesc"),
    },
    {
      value: "qqbot" as const,
      label: t("settings.gateway.platform.qqbot"),
      desc: t("settings.gateway.platform.qqbotDesc"),
    },
  ])

  const feishuDomainOptions = createMemo(() => [
    { value: "feishu", label: t("settings.gateway.field.feishuDomain.feishu") },
    { value: "lark", label: t("settings.gateway.field.feishuDomain.lark") },
  ])

  const qqModeOptions = createMemo(() => [
    { value: "websocket", label: t("settings.gateway.field.qqMode.websocket") },
    { value: "webhook", label: t("settings.gateway.field.qqMode.webhook") },
  ])

  const permPolicyOptions = createMemo(() => [
    { value: "ask" as const, label: t("settings.gateway.field.permissionPolicy.ask") },
    { value: "auto" as const, label: t("settings.gateway.field.permissionPolicy.auto") },
  ])

  const groupPolicyOptions = createMemo(() => [
    { value: "mention" as const, label: t("settings.gateway.field.groupPolicy.mention") },
    { value: "all" as const, label: t("settings.gateway.field.groupPolicy.all") },
    { value: "disabled" as const, label: t("settings.gateway.field.groupPolicy.disabled") },
  ])

  const buildOptions = (): Record<string, unknown> => {
    const p = platform()
    if (p === "feishu") {
      return { domain: feishuDomain(), streamPreview: streamPreview() }
    }
    if (p === "qqbot") {
      return { mode: qqMode(), sandbox: qqSandbox() }
    }
    return {}
  }

  const parseAllowFrom = (): string[] => {
    const entries = allowFromText()
      .split(/[\s,，]+/)
      .map((item) => item.trim())
      .filter(Boolean)
    return entries.length > 0 ? entries : ["*"]
  }

  const platformHint = createMemo(() => {
    const p = platform()
    if (p === "feishu") return t("settings.gateway.hint.feishu")
    if (p === "dingtalk") return t("settings.gateway.hint.dingtalk")
    return t("settings.gateway.hint.qqbot")
  })

  const hasBoundQQSecret = createMemo(() => platform() === "qqbot" && Boolean(qqBindTaskId()))

  const canSubmit = createMemo(() => {
    if (!name().trim() || !appId().trim()) return false
    if (!editing && !appSecret().trim() && !hasBoundQQSecret()) return false
    return true
  })

  const canTest = createMemo(() => Boolean(appId().trim() || hasBoundQQSecret()))

  const handleTest = async () => {
    if (testing() || !canTest()) return
    setTesting(true)
    setTestResult(undefined)
    try {
      const res = await gatewayAPI.channel.test({
        channelID: initial?.id,
        platform: platform(),
        appId: appId().trim(),
        appSecret: appSecret().trim() || undefined,
        qqBindTaskId: hasBoundQQSecret() ? qqBindTaskId() : undefined,
        options: buildOptions(),
      })
      setTestResult(res)
    } catch (error) {
      setTestResult({ ok: false, message: formatServerError(error, t) })
    } finally {
      setTesting(false)
    }
  }

  const handleSave = async () => {
    if (!canSubmit() || saving()) return
    setSaving(true)
    try {
      const body = {
        name: name().trim(),
        platform: platform(),
        enabled: enabled(),
        appId: appId().trim(),
        appSecret: appSecret().trim() || undefined,
        qqBindTaskId: hasBoundQQSecret() ? qqBindTaskId() : undefined,
        options: buildOptions(),
        defaultDirectory: defaultDirectory().trim(),
        defaultModel: defaultModel().trim(),
        permissionPolicy: permissionPolicy(),
        groupPolicy: groupPolicy(),
        allowFrom: parseAllowFrom(),
      }
      if (initial) {
        await gatewayAPI.channel.update({ channelID: initial.id, ...body })
        showToast({ variant: "success", title: t("settings.gateway.toast.updated") })
      } else {
        await gatewayAPI.channel.create(body)
        showToast({ variant: "success", title: t("settings.gateway.toast.created") })
      }
      stopQRPolling()
      props.onSaved()
      dialog.close()
    } catch (error) {
      showToast({
        variant: "error",
        title: t("common.requestFailed"),
        description: formatServerError(error, t),
      })
    } finally {
      setSaving(false)
    }
  }

  const copyWebhook = () => {
    const path = initial?.webhookPath
    if (!path) return
    void navigator.clipboard.writeText(path)
    showToast({ variant: "success", title: t("settings.gateway.webhookCopied") })
  }

  const selectPlatform = (next: GatewayPlatformKind) => {
    if (editing || platform() === next) return
    setPlatform(next)
    setTestResult(undefined)
    setQrStatus("idle")
    setQqBindTaskId(undefined)
  }

  return (
    <Dialog size="large" variant="settings">
      <DialogHeader>
        <DialogTitleGroup
          title={editing ? t("settings.gateway.dialog.editTitle") : t("settings.gateway.dialog.createTitle")}
        />
      </DialogHeader>
      <DialogBody class="min-h-0 flex-1 overflow-hidden">
        <div class="gateway-dialog-scroll" data-scrollable>
          <Show when={!editing}>
            <div class="flex flex-col gap-2">
              <span class="gateway-dialog-section-label">{t("settings.gateway.field.platform")}</span>
              <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <For each={platformCards()}>
                  {(card) => (
                    <button
                      type="button"
                      class="gateway-platform-card"
                      data-selected={platform() === card.value}
                      aria-pressed={platform() === card.value}
                      onClick={() => selectPlatform(card.value)}
                    >
                      <div class="gateway-platform-card-head">
                        <GatewayPlatformAvatar platform={card.value} />
                        <Show when={platform() === card.value}>
                          <Icon name="circle-check" size="small" class="text-v2-text-text-strong" />
                        </Show>
                      </div>
                      <div class="flex flex-col gap-0.5">
                        <span class="gateway-platform-card-title">{card.label}</span>
                        <span class="gateway-platform-card-desc">{card.desc}</span>
                      </div>
                    </button>
                  )}
                </For>
              </div>
            </div>
          </Show>

          <Field class="min-w-0">
            <Field.Label>{t("settings.gateway.field.name")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              placeholder={t("settings.gateway.field.namePlaceholder")}
              value={name()}
              onInput={(e) => setName(e.currentTarget.value)}
            />
          </Field>

          <Show when={platform() !== "qqbot" || qqAuthMode() === "manual"}>
            <div class="gateway-hint-box">{platformHint()}</div>
          </Show>

          <Show when={platform() === "qqbot"}>
            <div class="gateway-segmented" role="tablist">
              <button
                type="button"
                role="tab"
                class="gateway-segmented-btn"
                data-active={qqAuthMode() === "qr"}
                aria-selected={qqAuthMode() === "qr"}
                onClick={() => {
                  setQqAuthMode("qr")
                  if (qrStatus() === "idle" || qrStatus() === "expired" || qrStatus() === "error") {
                    void startQQQRFlow()
                  }
                }}
              >
                {t("settings.gateway.qq.authMode.qr")}
              </button>
              <button
                type="button"
                role="tab"
                class="gateway-segmented-btn"
                data-active={qqAuthMode() === "manual"}
                aria-selected={qqAuthMode() === "manual"}
                onClick={() => {
                  setQqAuthMode("manual")
                  stopQRPolling()
                }}
              >
                {t("settings.gateway.qq.authMode.manual")}
              </button>
            </div>
          </Show>

          <Show when={platform() === "qqbot" && qqAuthMode() === "qr"}>
            <div class="gateway-qr-panel" classList={{ "gateway-qr-panel--center": qrStatus() !== "pending" }}>
              <Show when={qrStatus() === "loading"}>
                <div class="flex items-center gap-2 py-8 text-13-regular text-v2-text-text-muted">
                  <Loader />
                  <span>{t("settings.gateway.qq.qr.loading")}</span>
                </div>
              </Show>

              <Show when={qrStatus() === "pending" && qrTask()}>
                {(task) => (
                  <>
                    <div class="gateway-qr-frame">
                      <img src={task().qrImage} alt="QQ Bot QR Code" />
                    </div>
                    <div class="gateway-qr-info">
                      <div class="flex items-center gap-2 text-13-medium text-v2-text-text-strong">
                        <Loader />
                        <span>{t("settings.gateway.qq.qr.pending")}</span>
                      </div>
                      <p class="m-0 text-12-regular text-v2-text-text-muted">{platformHint()}</p>
                      <div class="flex flex-wrap items-center gap-2 pt-1">
                        <Button size="small" variant="outline" icon="refresh" onClick={() => void startQQQRFlow()}>
                          {t("settings.gateway.qq.qr.refresh")}
                        </Button>
                        <a
                          href={task().connectURL}
                          target="_blank"
                          rel="noopener noreferrer"
                          class="inline-flex items-center gap-1 text-12-regular text-v2-text-text-muted transition-colors hover:text-v2-text-text-base"
                        >
                          <span>{t("settings.gateway.qq.qr.openLink")}</span>
                          <Icon name="arrow-up-right" size="small" />
                        </a>
                      </div>
                    </div>
                  </>
                )}
              </Show>

              <Show when={qrStatus() === "completed"}>
                <div class="flex w-full flex-col items-center gap-2.5 py-2 text-center">
                  <span class="gateway-status-pill" data-state="connected">
                    <span class="gateway-status-dot" />
                    AppID: {appId()}
                  </span>
                  <p class="m-0 text-13-regular text-v2-text-text-base">
                    {t("settings.gateway.qq.qr.completed", { appId: appId() })}
                  </p>
                  <Button size="small" variant="outline" icon="refresh" onClick={() => void startQQQRFlow()}>
                    {t("settings.gateway.qq.qr.rebind")}
                  </Button>
                </div>
              </Show>

              <Show when={qrStatus() === "expired" || qrStatus() === "error"}>
                <div class="flex flex-col items-center gap-3 py-4 text-center">
                  <p class="m-0 text-13-regular text-v2-state-fg-danger">
                    {qrError() || t("settings.gateway.qq.qr.expired")}
                  </p>
                  <Button size="small" variant="outline" icon="refresh" onClick={() => void startQQQRFlow()}>
                    {t("settings.gateway.qq.qr.refresh")}
                  </Button>
                </div>
              </Show>
            </div>
          </Show>

          <Show when={platform() !== "qqbot" || qqAuthMode() === "manual"}>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field class="min-w-0">
                <Field.Label>
                  {platform() === "dingtalk" ? t("settings.gateway.field.clientId") : t("settings.gateway.field.appId")}
                </Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  autocomplete="off"
                  spellcheck={false}
                  value={appId()}
                  onInput={(e) => setAppId(e.currentTarget.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>
                  {platform() === "dingtalk"
                    ? t("settings.gateway.field.clientSecret")
                    : t("settings.gateway.field.appSecret")}
                </Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  type="password"
                  autocomplete="off"
                  placeholder={editing && initial?.hasSecret ? t("settings.gateway.field.secretKeepHint") : ""}
                  value={appSecret()}
                  onInput={(e) => setAppSecret(e.currentTarget.value)}
                />
              </Field>
            </div>
          </Show>

          <Show when={platform() === "feishu"}>
            <div class="gateway-dialog-section">
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label>{t("settings.gateway.field.feishuDomain")}</Field.Label>
                  <Select
                    class="!w-full min-w-0"
                    appearance="base"
                    options={feishuDomainOptions()}
                    current={feishuDomainOptions().find((o) => o.value === feishuDomain()) ?? feishuDomainOptions()[0]}
                    value={(o) => o.value}
                    label={(o) => o.label}
                    onSelect={(o) => o && setFeishuDomain(o.value)}
                  />
                </Field>
                <div class="flex items-end pb-1">
                  <Switch checked={streamPreview()} onChange={setStreamPreview}>
                    {t("settings.gateway.field.streamPreview")}
                  </Switch>
                </div>
              </div>
            </div>
          </Show>

          <Show when={platform() === "qqbot"}>
            <div class="gateway-dialog-section">
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label>{t("settings.gateway.field.qqMode")}</Field.Label>
                  <Select
                    class="!w-full min-w-0"
                    appearance="base"
                    options={qqModeOptions()}
                    current={qqModeOptions().find((o) => o.value === qqMode()) ?? qqModeOptions()[0]}
                    value={(o) => o.value}
                    label={(o) => o.label}
                    onSelect={(o) => o && setQqMode(o.value)}
                  />
                </Field>
                <div class="flex items-end pb-1">
                  <Switch checked={qqSandbox()} onChange={setQqSandbox}>
                    {t("settings.gateway.field.qqSandbox")}
                  </Switch>
                </div>
              </div>
              <Show when={qqMode() === "webhook" && initial?.webhookPath}>
                <Field class="min-w-0">
                  <Field.Label>{t("settings.gateway.field.webhookUrl")}</Field.Label>
                  <div class="flex items-center gap-2">
                    <TextInput class="min-w-0 flex-1" readOnly value={initial?.webhookPath ?? ""} />
                    <Button size="small" variant="outline" icon="copy" onClick={copyWebhook}>
                      {t("settings.gateway.action.copyWebhook")}
                    </Button>
                  </div>
                </Field>
              </Show>
            </div>
          </Show>

          <div class="gateway-dialog-section">
            <span class="gateway-dialog-section-label">{t("settings.gateway.section.routing")}</span>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field class="min-w-0">
                <Field.Label>{t("settings.gateway.field.defaultDirectory")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  placeholder={t("settings.gateway.field.defaultDirectoryPlaceholder")}
                  value={defaultDirectory()}
                  onInput={(e) => setDefaultDirectory(e.currentTarget.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>{t("settings.gateway.field.defaultModel")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  placeholder={t("settings.gateway.field.defaultModelPlaceholder")}
                  value={defaultModel()}
                  onInput={(e) => setDefaultModel(e.currentTarget.value)}
                />
              </Field>
            </div>

            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field class="min-w-0">
                <Field.Label>{t("settings.gateway.field.permissionPolicy")}</Field.Label>
                <Select
                  class="!w-full min-w-0"
                  appearance="base"
                  options={permPolicyOptions()}
                  current={permPolicyOptions().find((o) => o.value === permissionPolicy()) ?? permPolicyOptions()[0]}
                  value={(o) => o.value}
                  label={(o) => o.label}
                  onSelect={(o) => o && setPermissionPolicy(o.value)}
                />
              </Field>
              <Field class="min-w-0">
                <Field.Label>{t("settings.gateway.field.groupPolicy")}</Field.Label>
                <Select
                  class="!w-full min-w-0"
                  appearance="base"
                  options={groupPolicyOptions()}
                  current={groupPolicyOptions().find((o) => o.value === groupPolicy()) ?? groupPolicyOptions()[0]}
                  value={(o) => o.value}
                  label={(o) => o.label}
                  onSelect={(o) => o && setGroupPolicy(o.value)}
                />
              </Field>
            </div>

            <Field class="min-w-0">
              <Field.Label>{t("settings.gateway.field.allowFrom")}</Field.Label>
              <TextInput
                class="!w-full min-w-0"
                placeholder={t("settings.gateway.field.allowFromPlaceholder")}
                value={allowFromText()}
                onInput={(e) => setAllowFromText(e.currentTarget.value)}
              />
            </Field>

            <Switch checked={enabled()} onChange={setEnabled}>
              {t("settings.gateway.field.enabled")}
            </Switch>
          </div>
        </div>
      </DialogBody>
      <DialogFooter>
        <div class="gateway-dialog-footer-bar">
          <div class="gateway-dialog-footer-left">
            <Button size="small" variant="outline" disabled={testing() || !canTest()} onClick={() => void handleTest()}>
              {testing() ? t("common.loading") : t("settings.gateway.action.test")}
            </Button>
            <Show when={testResult()}>
              {(res) => (
                <div class="flex min-w-0 items-center gap-1.5 text-12-regular">
                  <Badge variant={res().ok ? "accent" : "danger"}>
                    {res().ok ? t("settings.gateway.toast.testOk") : t("settings.gateway.toast.testFailed")}
                  </Badge>
                  <Show when={!res().ok && res().message}>
                    <span class="truncate text-v2-state-fg-danger" title={res().message}>
                      {res().message}
                    </span>
                  </Show>
                </div>
              )}
            </Show>
          </div>
          <div class="gateway-dialog-footer-right">
            <Button variant="ghost-muted" onClick={() => dialog.close()}>
              {t("common.cancel")}
            </Button>
            <Button variant="submit" disabled={!canSubmit() || saving()} onClick={() => void handleSave()}>
              {t("common.save")}
            </Button>
          </div>
        </div>
      </DialogFooter>
    </Dialog>
  )
}
