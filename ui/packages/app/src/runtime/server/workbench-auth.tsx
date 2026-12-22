import { Match, Switch, Show, createSignal, onCleanup, onMount, type ParentProps } from "solid-js"
import { useQueryClient } from "@tanstack/solid-query"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { TextInput } from "@opencode/ui/text-input"
import { readStoredLocale, useLanguage } from "@/runtime/i18n/language"
import { withBasePath } from "@/runtime/platform/base-path"
import { hydrateRemote, resetRemoteSession } from "@/runtime/persistence/kv"

function formField(fields: FormData, key: string): string {
  const value = fields.get(key)
  return typeof value === "string" ? value : ""
}

type CaptchaData = { id: string; contentType: string; data: string }

type AuthState =
  | { phase: "checking" | "ready" | "local" | "failed" }
  | { phase: "login" | "submitting"; error?: string; captcha?: CaptchaData }
  | { phase: "bootstrap" | "bootstrapping"; error?: string }

async function readErrorMessage(response: Response, fallback: string): Promise<string> {
  try {
    const body = (await response.json()) as {
      detail?: unknown
      message?: unknown
      errors?: Array<{ message?: unknown }>
    }
    if (typeof body.detail === "string" && body.detail.trim()) return body.detail.trim()
    if (typeof body.message === "string" && body.message.trim()) return body.message.trim()
    const first = body.errors?.[0]?.message
    if (typeof first === "string" && first.trim()) return first.trim()
  } catch {
    // Response is not JSON; fall back to localized message.
  }
  return fallback
}

export function WorkbenchAuth(props: ParentProps) {
  const language = useLanguage()
  let dialog: ReturnType<typeof useDialog> | undefined
  let queryClient: ReturnType<typeof useQueryClient> | undefined
  try {
    dialog = useDialog()
  } catch {
    // Rendered outside DialogProvider (e.g. unit test).
  }
  try {
    queryClient = useQueryClient()
  } catch {
    // Rendered outside QueryClientProvider (e.g. unit test).
  }
  const clearSessionUI = () => {
    dialog?.close()
    queryClient?.clear()
    resetRemoteSession()
  }
  const [state, setState] = createSignal<AuthState>({ phase: "checking" })
  const controller = new AbortController()
  let loginInFlight = false
  const request = (path: string, options?: RequestInit) =>
    fetch(withBasePath(path), {
      ...options,
      credentials: "same-origin",
      signal: controller.signal,
      cache: "no-store",
    })

  async function loginScreen(error?: string) {
    if (loginInFlight && error === undefined) return
    loginInFlight = true
    try {
      clearSessionUI()
      const response = await request("/api/v1/captcha/config")
      if (!response.ok) throw new Error("captcha configuration unavailable")
      const config = (await response.json()) as { loginEnabled: boolean }
      if (!config.loginEnabled) return setState({ phase: "login", error })
      const image = await request("/api/v1/captcha/generate")
      if (!image.ok) throw new Error("captcha unavailable")
      setState({
        phase: "login",
        error,
        captcha: (await image.json()) as CaptchaData,
      })
    } finally {
      loginInFlight = false
    }
  }

  async function verify(initial = false) {
    try {
      if (initial) {
        const response = await request("/api/v1/ui/config")
        if (!response.ok) throw new Error("workbench configuration unavailable")
        const config = (await response.json()) as { noAuth?: boolean; needsBootstrap?: boolean }
        if (config.noAuth) return setState({ phase: "local" })
        if (config.needsBootstrap) {
          clearSessionUI()
          return setState({ phase: "bootstrap" })
        }
      }
      const response = await request("/api/v1/user/info")
      if (response.ok) return setState({ phase: "ready" })
      if (response.status === 401 || response.status === 403) return await loginScreen()
      if (initial) setState({ phase: "failed" })
    } catch {
      if (!controller.signal.aborted && initial) setState({ phase: "failed" })
    }
  }

  onMount(() => {
    void verify(true)
    const onUnauthorized = () => {
      if (state().phase === "ready") {
        // Verify against the local workbench auth endpoint so a 401 from an
        // external/secondary server never evicts a valid local session.
        void verify().catch(() => {
          if (!controller.signal.aborted) setState({ phase: "failed" })
        })
      }
    }
    window.addEventListener("pinecode:unauthorized", onUnauthorized)
    const timer = window.setInterval(() => {
      if (state().phase === "ready") void verify()
    }, 15_000)
    onCleanup(() => {
      window.removeEventListener("pinecode:unauthorized", onUnauthorized)
      window.clearInterval(timer)
      controller.abort()
    })
  })

  async function signin(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault()
    const current = state()
    if (current.phase !== "login") return
    const fields = new FormData(event.currentTarget)
    setState({ ...current, phase: "submitting", error: undefined })
    try {
      const response = await request("/api/v1/user/browser-session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          username: fields.get("username"),
          password: fields.get("password"),
          captcha: fields.get("captcha") ?? undefined,
          captchaId: current.captcha?.id,
        }),
      })
      if (response.ok) return void setState({ phase: "ready" })
      const reason = await readErrorMessage(response, language.t("auth.failed"))
      await loginScreen(reason)
    } catch {
      if (!controller.signal.aborted) setState({ phase: "failed" })
    }
  }

  async function bootstrap(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault()
    const current = state()
    if (current.phase !== "bootstrap") return
    const fields = new FormData(event.currentTarget)
    const username = formField(fields, "username").trim()
    const password = formField(fields, "password")
    const confirm = formField(fields, "confirmPassword")
    if (password !== confirm) {
      setState({ phase: "bootstrap", error: language.t("auth.passwordMismatch") })
      return
    }
    setState({ phase: "bootstrapping", error: undefined })
    try {
      const response = await request("/api/v1/user/bootstrap", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username, password }),
      })
      if (response.ok) return void setState({ phase: "ready" })
      if (response.status === 409) return await loginScreen()
      const reason = await readErrorMessage(response, language.t("auth.actionFailed"))
      setState({ phase: "bootstrap", error: reason })
    } catch {
      if (!controller.signal.aborted) setState({ phase: "failed" })
    }
  }

  const loginForm = () => {
    const current = state()
    return current.phase === "login" || current.phase === "submitting" ? current : undefined
  }

  const bootstrapForm = () => {
    const current = state()
    return current.phase === "bootstrap" || current.phase === "bootstrapping" ? current : undefined
  }

  return (
    <Switch>
      <Match when={state().phase === "ready" || state().phase === "local"}>
        <Show when={state().phase === "local"}>
          <div
            role="status"
            class="pointer-events-none fixed bottom-2 right-2 z-50 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-2.5 py-1 text-11-regular text-v2-text-text-muted shadow-xs sm:bottom-auto sm:right-3 sm:top-10"
          >
            {language.t("auth.localMode")}
          </div>
        </Show>
        <HydrationGate>{props.children}</HydrationGate>
      </Match>

      <Match when={bootstrapForm()}>
        {(current) => (
          <main class="grid min-h-[100dvh] place-items-center bg-v2-background-bg-layer-01 p-3 sm:p-4">
            <form
              class="flex w-full max-w-[380px] flex-col gap-4 rounded-xl border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-5 shadow-sm sm:p-6"
              onSubmit={bootstrap}
            >
              <div class="flex flex-col gap-1">
                <h1 class="m-0 text-16-medium text-v2-text-text-base">{language.t("auth.bootstrapTitle")}</h1>
                <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("auth.bootstrapDescription")}</p>
              </div>
              <Field>
                <Field.Label>{language.t("auth.newUsername")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  name="username"
                  autocomplete="username"
                  appearance="large"
                  minLength={2}
                  required
                />
              </Field>
              <Field>
                <Field.Label>{language.t("auth.password")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  name="password"
                  type="password"
                  autocomplete="new-password"
                  appearance="large"
                  minLength={6}
                  required
                />
              </Field>
              <Field>
                <Field.Label>{language.t("auth.confirmPassword")}</Field.Label>
                <TextInput
                  class="!w-full min-w-0"
                  name="confirmPassword"
                  type="password"
                  autocomplete="new-password"
                  appearance="large"
                  minLength={6}
                  required
                />
              </Field>
              <Show when={current().error}>
                {(err) => (
                  <p
                    role="alert"
                    class="m-0 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger px-3 py-2 text-12-regular text-v2-state-fg-danger"
                  >
                    {err()}
                  </p>
                )}
              </Show>
              <Button
                variant="submit"
                size="large"
                class="w-full justify-center"
                disabled={state().phase === "bootstrapping"}
                type="submit"
              >
                {language.t("auth.bootstrapSubmit")}
              </Button>
            </form>
          </main>
        )}
      </Match>

      <Match when={loginForm()}>
        {(current) => (
          <main class="grid min-h-[100dvh] place-items-center bg-v2-background-bg-layer-01 p-3 sm:p-4">
            <form
              class="flex w-full max-w-[380px] flex-col gap-4 rounded-xl border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base p-5 shadow-sm sm:p-6"
              onSubmit={signin}
            >
              <div class="flex flex-col gap-1">
                <h1 class="m-0 text-16-medium text-v2-text-text-base">{language.t("auth.signin")}</h1>
                <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("auth.signinDescription")}</p>
              </div>
              <Field>
                <Field.Label>{language.t("auth.username")}</Field.Label>
                <TextInput class="!w-full min-w-0" name="username" autocomplete="username" appearance="large" required />
              </Field>
              <Field>
                <Field.Label>{language.t("auth.password")}</Field.Label>
                <TextInput class="!w-full min-w-0" name="password" type="password" autocomplete="current-password" appearance="large" required />
              </Field>
              <Show when={current().captcha}>
                {(captcha) => (
                  <Field>
                    <Field.Label>{language.t("auth.captcha")}</Field.Label>
                    <div class="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                      <img
                        alt={language.t("auth.captcha")}
                        class="h-9 shrink-0 rounded-md border-[0.5px] border-v2-border-border-muted cursor-pointer"
                        title={language.t("auth.refreshCaptcha")}
                        onClick={() => void loginScreen(current().error)}
                        src={`data:${captcha().contentType};base64,${captcha().data}`}
                      />
                      <TextInput name="captcha" appearance="large" class="min-w-0 flex-1" required />
                    </div>
                  </Field>
                )}
              </Show>
              <Show when={current().error}>
                {(err) => (
                  <p
                    role="alert"
                    class="m-0 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger px-3 py-2 text-12-regular text-v2-state-fg-danger"
                  >
                    {err()}
                  </p>
                )}
              </Show>
              <Button
                variant="submit"
                size="large"
                class="w-full justify-center"
                disabled={state().phase === "submitting"}
                type="submit"
              >
                {language.t("auth.signin")}
              </Button>
            </form>
          </main>
        )}
      </Match>

      <Match when={state().phase === "failed"}>
        <main class="grid min-h-[100dvh] place-content-center gap-3 bg-v2-background-bg-layer-01 p-4 text-center">
          <p role="alert" class="m-0 text-13-regular text-v2-state-fg-danger">
            {language.t("auth.unavailable")}
          </p>
          <div class="flex justify-center">
            <Button
              variant="outline"
              onClick={() => {
                setState({ phase: "checking" })
                void verify(true)
              }}
            >
              {language.t("usage.retry")}
            </Button>
          </div>
        </main>
      </Match>

      <Match when={state().phase === "checking"}>
        <main
          class="flex min-h-[100dvh] items-center justify-center gap-2 bg-v2-background-bg-layer-01 text-13-regular text-v2-text-text-muted"
          role="status"
        >
          <Loader />
          <span>{language.t("auth.checking")}</span>
        </main>
      </Match>
    </Switch>
  )
}

function HydrationGate(props: ParentProps) {
  const language = useLanguage()
  const [ready, setReady] = createSignal(false)
  let alive = true
  onCleanup(() => {
    alive = false
  })
  onMount(() => {
    void hydrateRemote({ timeoutMs: 1500 }).then(() => {
      const stored = readStoredLocale()
      if (stored && stored !== language.locale()) language.setLocale(stored)
      if (alive) setReady(true)
    })
  })

  return (
    <Show
      when={ready()}
      fallback={
        <main class="grid min-h-[100dvh] place-items-center bg-v2-background-bg-layer-01">
          <Loader />
        </main>
      }
    >
      {props.children}
    </Show>
  )
}
