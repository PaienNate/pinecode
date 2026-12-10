import { Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { Icon } from "@opencode/ui/icon"
import { Loader } from "@opencode/ui/loader"
import { TextInput } from "@opencode/ui/text-input"
import type { ProviderAuthDeviceResponse, ProviderAuthStatus } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { providerAPIKeyEnvVar } from "./presets"

export type SignInProviderType = "codex" | "neuraldeep" | "opencode" | "devin" | "kimi"

export function ProviderAuthField(props: {
  providerType: SignInProviderType
  providerName: string
  apiBase?: string
  proxy?: string
  mode?: string
  region?: string
  kimiIdentity?: string
  hasExplicitKey?: boolean
  onKimiIdentity?: (identity: string) => void
  onConnectedChange?: (connected: boolean) => void
}) {
  const language = useLanguage()
  const { api } = useServerSDK()

  const [status, setStatus] = createSignal<ProviderAuthStatus>({ connected: false, source: "none" })
  const [login, setLogin] = createSignal<ProviderAuthDeviceResponse | null>(null)
  const [loading, setLoading] = createSignal(false)
  const [saveRequired, setSaveRequired] = createSignal(false)
  const [pasteURL, setPasteURL] = createSignal("")
  const [error, setError] = createSignal("")
  const [copied, setCopied] = createSignal(false)

  let generation = 0
  let activeLogin: {
    providerType: SignInProviderType
    providerName: string
    loginID: string
    mode?: string
    region?: string
    kimiIdentity?: string
  } | null = null

  const trimmedName = () => props.providerName.trim()

  const cancelActive = () => {
    const current = activeLogin
    activeLogin = null
    if (!current) return
    void api.provider.auth.device
      .cancel({
        providerType: current.providerType,
        providerName: current.providerName,
        loginID: current.loginID,
        mode: current.mode,
        region: current.region,
        kimiIdentity: current.kimiIdentity,
      })
      .catch(() => {})
  }

  onCleanup(() => {
    generation++
    cancelActive()
  })

  const refreshStatus = async (gen: number, signal?: AbortSignal) => {
    const name = trimmedName()
    if (!name) {
      setStatus({ connected: false, source: "none" })
      return
    }
    try {
      const next = await api.provider.auth.status(
        {
          providerType: props.providerType,
          providerName: name,
          apiBase: props.providerType === "neuraldeep" ? props.apiBase : undefined,
          mode: props.providerType === "kimi" ? props.mode || "subscription" : undefined,
          region: props.providerType === "kimi" ? props.region || "global" : undefined,
          kimiIdentity: props.providerType === "kimi" ? props.kimiIdentity || undefined : undefined,
        },
        signal ? { signal } : undefined,
      )
      if (gen !== generation || !next) return
      setStatus(next)
      props.onConnectedChange?.(Boolean(next.connected))
    } catch (err) {
      if (gen !== generation || signal?.aborted) return
      setError(formatServerError(err, language.t))
    }
  }

  // Reload status whenever the identity of the sign-in target changes.
  createEffect(() => {
    const providerType = props.providerType
    const name = trimmedName()
    const apiBase = providerType === "neuraldeep" ? props.apiBase : ""
    const mode = providerType === "kimi" ? props.mode || "subscription" : ""
    const region = providerType === "kimi" ? props.region || "global" : ""
    const kimiIdentity = providerType === "kimi" ? props.kimiIdentity || "" : ""
    void apiBase
    void mode
    void region
    void kimiIdentity

    const isSameActiveKimi =
      activeLogin &&
      activeLogin.providerType === "kimi" &&
      providerType === "kimi" &&
      activeLogin.providerName === name &&
      activeLogin.kimiIdentity === kimiIdentity

    if (!isSameActiveKimi) {
      const gen = ++generation
      cancelActive()
      setLogin(null)
      setLoading(false)
      setSaveRequired(false)
      setError("")
      setPasteURL("")
      if (!name) {
        setStatus({ connected: false, source: "none" })
        props.onConnectedChange?.(false)
        return
      }
      const controller = new AbortController()
      void refreshStatus(gen, controller.signal)
      onCleanup(() => controller.abort())
    }
  })

  // Poll pending login attempt until completed or failed.
  createEffect(() => {
    const current = login()
    const loginID = current?.loginID
    if (!loginID || current?.status !== "pending") return

    const gen = generation
    const providerType = props.providerType
    const name = trimmedName()
    const mode = providerType === "kimi" ? props.mode || "subscription" : undefined
    const region = providerType === "kimi" ? props.region || "global" : undefined
    const kimiIdentity = providerType === "kimi" ? current.kimiIdentity || props.kimiIdentity || undefined : undefined

    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined

    const poll = async () => {
      try {
        const next = await api.provider.auth.device.poll({
          providerType,
          providerName: name,
          loginID,
          mode,
          region,
          kimiIdentity,
        })
        if (cancelled || gen !== generation || !next) return

        if (next.status === "completed") {
          activeLogin = null
          setLogin(null)
          setLoading(false)
          setPasteURL("")
          if (providerType === "kimi" && next.saveRequired) {
            setSaveRequired(true)
            setStatus({ connected: false, source: "managed" })
            props.onConnectedChange?.(true)
            return
          }
          await refreshStatus(gen)
          props.onConnectedChange?.(true)
          return
        }

        if (next.status === "failed") {
          activeLogin = null
          setLoading(false)
          setLogin((prev) => (prev ? { ...prev, status: "failed", error: next.error } : null))
          setError(next.error || language.t("settings.providers.auth.failed"))
          return
        }

        if (next.error) setError(next.error)
        timer = setTimeout(() => void poll(), 1000)
      } catch (err) {
        if (cancelled || gen !== generation) return
        activeLogin = null
        setLoading(false)
        setLogin(null)
        setError(formatServerError(err, language.t))
      }
    }

    timer = setTimeout(() => void poll(), 600)
    onCleanup(() => {
      cancelled = true
      if (timer) clearTimeout(timer)
    })
  })

  const signIn = async () => {
    const name = trimmedName()
    if (!name || loading()) return
    const gen = ++generation
    cancelActive()
    setLoading(true)
    setError("")
    setSaveRequired(false)
    setLogin(null)

    try {
      const next = await api.provider.auth.device.start({
        providerType: props.providerType,
        providerName: name,
        apiBase: props.providerType === "neuraldeep" ? props.apiBase : undefined,
        proxy: props.proxy,
        mode: props.providerType === "kimi" ? props.mode || "subscription" : undefined,
        region: props.providerType === "kimi" ? props.region || "global" : undefined,
        kimiIdentity: props.providerType === "kimi" ? props.kimiIdentity || undefined : undefined,
      })
      if (gen !== generation || !next) return
      if (!next.loginID || !next.verificationURL) {
        throw new Error(language.t("settings.providers.auth.incompleteResponse"))
      }

      if (props.providerType === "kimi" && next.kimiIdentity && next.kimiIdentity !== props.kimiIdentity) {
        activeLogin = {
          providerType: props.providerType,
          providerName: name,
          loginID: next.loginID,
          mode: next.mode,
          region: next.region,
          kimiIdentity: next.kimiIdentity,
        }
        props.onKimiIdentity?.(next.kimiIdentity)
      } else {
        activeLogin = {
          providerType: props.providerType,
          providerName: name,
          loginID: next.loginID,
          mode: props.mode,
          region: props.region,
          kimiIdentity: props.kimiIdentity,
        }
      }

      setLogin(next)
      // OpenCode displays the device code for side-by-side comparison before opening Console.
      if (props.providerType !== "opencode") {
        window.open(next.verificationURL, "_blank", "noopener,noreferrer")
      }
    } catch (err) {
      if (gen !== generation) return
      setLoading(false)
      setError(formatServerError(err, language.t))
    }
  }

  const cancelSignIn = () => {
    generation++
    cancelActive()
    setLogin(null)
    setLoading(false)
  }

  const signOut = async () => {
    const name = trimmedName()
    if (!name || loading()) return
    const gen = ++generation
    cancelActive()
    setLoading(true)
    setError("")
    setLogin(null)
    setSaveRequired(false)
    try {
      const next = await api.provider.auth.logout({
        providerType: props.providerType,
        providerName: name,
        proxy: props.providerType === "neuraldeep" ? props.proxy : undefined,
        mode: props.providerType === "kimi" ? props.mode || "subscription" : undefined,
        region: props.providerType === "kimi" ? props.region || "global" : undefined,
        kimiIdentity: props.providerType === "kimi" ? props.kimiIdentity || undefined : undefined,
      })
      if (gen !== generation || !next) return
      setStatus(next)
      props.onConnectedChange?.(Boolean(next.connected))
    } catch (err) {
      if (gen !== generation) return
      setError(formatServerError(err, language.t))
    } finally {
      if (gen === generation) setLoading(false)
    }
  }

  const submitPaste = async () => {
    const current = login()
    const raw = pasteURL().trim()
    if (!current?.loginID || !raw) return
    setError("")
    try {
      await api.provider.auth.device.paste({
        providerType: props.providerType,
        providerName: trimmedName(),
        loginID: current.loginID,
        url: raw,
      })
    } catch (err) {
      setError(formatServerError(err, language.t))
    }
  }

  const copyCode = async (code: string) => {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch {
      // Clipboard may be unavailable on non-HTTPS origins.
    }
  }

  const isCLISource = () => status().source === "codex_cli" || status().source === "devin_cli" || status().source === "cli"

  const shadowed = createMemo(() => {
    const s = status()
    if (!s.connected) return false
    if (props.providerType !== "neuraldeep" && props.providerType !== "opencode" && props.providerType !== "devin") {
      return false
    }
    return Boolean(props.hasExplicitKey || ["api_key", "api_key_command", "env"].includes(s.source))
  })

  const hubMismatch = createMemo(() => {
    const s = status()
    if (props.providerType !== "neuraldeep" || !s.connected || shadowed() || !s.hub || !s.endpointHub) return false
    return s.hub.replace(/\/+$/, "").toLowerCase() !== s.endpointHub.replace(/\/+$/, "").toLowerCase()
  })

  const connectedSummary = createMemo(() => {
    const s = status()
    if (!s.connected) return ""
    switch (props.providerType) {
      case "codex":
        return s.source === "codex_cli"
          ? language.t("settings.providers.auth.codex.viaCli")
          : language.t("settings.providers.auth.codex.connected")
      case "neuraldeep":
        return language.t("settings.providers.auth.connectedWithAccount", {
          account: s.masked || s.account || "NeuralDeep",
        })
      case "opencode":
        return language.t("settings.providers.auth.connectedWithAccount", {
          account: s.account || s.masked || "OpenCode",
        })
      case "devin":
        return s.source === "devin_cli"
          ? language.t("settings.providers.auth.devin.viaCli")
          : language.t("settings.providers.auth.connectedWithAccount", {
              account: s.account || s.masked || "Devin",
            })
      case "kimi":
        return s.source === "cli"
          ? language.t("settings.providers.auth.kimi.viaCli")
          : language.t("settings.providers.auth.kimi.connected")
    }
  })

  const signInButtonLabel = createMemo(() => {
    switch (props.providerType) {
      case "codex":
        return language.t("settings.providers.auth.codex.signIn")
      case "neuraldeep":
        return language.t("settings.providers.auth.neuraldeep.signIn")
      case "opencode":
        return language.t("settings.providers.auth.opencode.signIn")
      case "devin":
        return language.t("settings.providers.auth.devin.signIn")
      case "kimi":
        return language.t("settings.providers.auth.kimi.signIn")
    }
  })

  const canSignOut = () => {
    const s = status()
    if (!s.connected) return false
    if (isCLISource()) return false
    if (["api_key", "api_key_command", "env"].includes(s.source)) return false
    return true
  }

  return (
    <div
      class="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5"
      data-testid={`provider-auth-${props.providerType}`}
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex min-w-0 flex-1 flex-col gap-0.5">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-13-medium text-v2-text-text-strong">
              {language.t("settings.providers.auth.title")}
            </span>
            <Show when={status().connected}>
              <Badge variant="subtle">{language.t("settings.providers.auth.badgeConnected")}</Badge>
            </Show>
            <Show when={saveRequired()}>
              <Badge variant="subtle">{language.t("settings.providers.auth.badgeSaveRequired")}</Badge>
            </Show>
          </div>
          <p class="m-0 text-12-regular text-v2-text-text-muted">
            {status().connected
              ? connectedSummary()
              : saveRequired()
                ? language.t("settings.providers.auth.kimi.saveRequired")
                : language.t(`settings.providers.auth.${props.providerType}.desc`)}
          </p>
        </div>

        <div class="flex items-center gap-2">
          <Show when={canSignOut()}>
            <Button size="small" variant="ghost-danger" disabled={loading()} onClick={() => void signOut()}>
              {language.t("settings.providers.auth.signOut")}
            </Button>
          </Show>
          <Show when={!status().connected && !saveRequired()}>
            <Show
              when={login()?.status === "pending"}
              fallback={
                <Button
                  size="small"
                  variant="submit"
                  disabled={!trimmedName() || loading()}
                  onClick={() => void signIn()}
                >
                  {loading() ? language.t("settings.providers.auth.starting") : signInButtonLabel()}
                </Button>
              }
            >
              <Button size="small" variant="ghost-muted" onClick={() => cancelSignIn()}>
                {language.t("common.cancel")}
              </Button>
            </Show>
          </Show>
        </div>
      </div>

      <Show when={!trimmedName()}>
        <p class="m-0 text-12-regular text-v2-text-text-muted">
          {language.t("settings.providers.auth.enterProviderId")}
        </p>
      </Show>

      <Show when={!status().connected && status().cliLoginRow}>
        <p class="m-0 text-12-regular text-v2-text-text-muted">
          {language.t("settings.providers.auth.codex.cliOtherRow", { row: status().cliLoginRow ?? "" })}
        </p>
      </Show>

      <Show when={shadowed()}>
        <p class="m-0 text-12-regular text-v2-state-fg-warning">
          {!props.hasExplicitKey && status().source === "env"
            ? language.t("settings.providers.auth.shadowedByEnv", { env: providerAPIKeyEnvVar(trimmedName()) })
            : language.t("settings.providers.auth.shadowedByKey")}
        </p>
      </Show>

      <Show when={hubMismatch()}>
        <p class="m-0 text-12-regular text-v2-state-fg-warning">
          {language.t("settings.providers.auth.neuraldeep.hubMismatch", {
            hub: status().hub ?? "",
            endpoint: props.apiBase ?? "",
          })}
        </p>
      </Show>

      <Show when={!status().connected && login()?.verificationURL}>
        {(url) => (
          <div class="flex flex-col gap-2.5 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-3">
            <Show when={login()?.userCode}>
              {(code) => (
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex flex-col gap-0.5">
                    <span class="text-12-regular text-v2-text-text-muted">
                      {language.t("settings.providers.auth.enterCode")}
                    </span>
                    <code class="break-all font-mono text-16-medium tracking-wider text-v2-text-text-strong">{code()}</code>
                  </div>
                  <Button size="small" variant="outline" onClick={() => void copyCode(code())}>
                    <Icon name={copied() ? "check" : "copy"} size="small" />
                    <span>
                      {copied()
                        ? language.t("settings.providers.auth.copied")
                        : language.t("settings.providers.auth.copyCode")}
                    </span>
                  </Button>
                </div>
              )}
            </Show>

            <div class="flex flex-wrap items-center gap-2.5">
              <a
                class="inline-flex items-center gap-1.5 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-2.5 py-1 text-12-medium text-v2-text-text-strong no-underline hover:bg-v2-overlay-simple-overlay-hover"
                href={url()}
                target="_blank"
                rel="noopener noreferrer"
              >
                <span>{language.t("settings.providers.auth.openSignInPage")}</span>
              </a>
              <Show when={login()?.status === "pending"}>
                <span class="inline-flex items-center gap-1.5 text-12-regular text-v2-text-text-muted">
                  <Loader />
                  <span>{language.t("settings.providers.auth.waiting")}</span>
                </span>
              </Show>
            </div>

            <Show when={props.providerType === "devin" && login()?.status === "pending"}>
              <div class="flex flex-col gap-1.5 border-t-[0.5px] border-v2-border-border-muted pt-2.5">
                <span class="text-12-regular text-v2-text-text-muted">
                  {language.t("settings.providers.auth.devin.pasteHint")}
                </span>
                <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                  <TextInput
                    class="!w-full min-w-0 flex-1 font-mono text-12-regular"
                    placeholder="http://127.0.0.1:…/callback?code=…&state=…"
                    value={pasteURL()}
                    onInput={(e) => setPasteURL(e.currentTarget.value)}
                  />
                  <Button size="small" variant="outline" class="shrink-0" disabled={!pasteURL().trim()} onClick={() => void submitPaste()}>
                    {language.t("settings.providers.auth.devin.pasteSubmit")}
                  </Button>
                </div>
              </div>
            </Show>
          </div>
        )}
      </Show>

      <Show when={error()}>
        <p role="alert" class="m-0 text-12-regular text-v2-state-fg-danger">
          {error()}
        </p>
      </Show>
    </div>
  )
}
