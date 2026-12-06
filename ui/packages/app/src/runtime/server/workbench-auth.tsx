import { Match, Switch, Show, createSignal, onCleanup, onMount, type ParentProps } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { withBasePath } from "@/runtime/platform/base-path"

type AuthState = { phase: "checking" | "ready" | "local" | "failed" } | { phase: "login" | "submitting"; error?: boolean; captcha?: { id: string; contentType: string; data: string } }

export function WorkbenchAuth(props: ParentProps) {
  const language = useLanguage()
  const [state, setState] = createSignal<AuthState>({ phase: "checking" })
  const controller = new AbortController()
  const request = (path: string, options?: RequestInit) => fetch(withBasePath(path), {
    ...options, credentials: "same-origin", signal: controller.signal, cache: "no-store",
  })
  async function loginScreen(error = false) {
    const response = await request("/api/v1/captcha/config")
    if (!response.ok) throw new Error("captcha configuration unavailable")
    const config = await response.json() as { loginEnabled: boolean }
    if (!config.loginEnabled) return setState({ phase: "login", error })
    const image = await request("/api/v1/captcha/generate")
    if (!image.ok) throw new Error("captcha unavailable")
    setState({
      phase: "login",
      error,
      captcha: (await image.json()) as { id: string; contentType: string; data: string },
    })
  }
  async function verify(initial = false) {
    try {
      if (initial) {
        const response = await request("/api/v1/ui/config")
        if (!response.ok) throw new Error("workbench configuration unavailable")
        const config = await response.json() as { noAuth?: boolean }
        if (config.noAuth) return setState({ phase: "local" })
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
    const timer = window.setInterval(() => {
      if (state().phase === "ready") void verify()
    }, 15_000)
    onCleanup(() => { window.clearInterval(timer); controller.abort() })
  })
  async function signin(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault()
    const current = state()
    if (current.phase !== "login") return
    const fields = new FormData(event.currentTarget)
    setState({ ...current, phase: "submitting" })
    try {
      const response = await request("/api/v1/user/browser-session", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: fields.get("username"), password: fields.get("password"), captcha: fields.get("captcha") ?? undefined, captchaId: current.captcha?.id }),
      })
      if (response.ok) return void setState({ phase: "ready" })
      await loginScreen(true)
    } catch {
      if (!controller.signal.aborted) setState({ phase: "failed" })
    }
  }
  const form = () => { const current = state(); return current.phase === "login" || current.phase === "submitting" ? current : undefined }
  return <Switch>
    <Match when={state().phase === "ready" || state().phase === "local"}>
      <Show when={state().phase === "local"}><div role="status" class="fixed right-3 top-10 z-50 rounded bg-v2-background-bg-muted px-2 py-1">{language.t("auth.localMode")}</div></Show>
      {props.children}
    </Match>
    <Match when={form()}>{(current) => <main class="grid min-h-screen place-items-center p-4"><form class="flex w-full max-w-sm flex-col gap-3 rounded-lg border border-v2-border-border-base p-6" onSubmit={signin}>
      <h1 class="m-0 text-lg">{language.t("auth.signin")}</h1>
      <label>{language.t("auth.username")}<input class="block w-full rounded border p-2" name="username" autocomplete="username" required /></label>
      <label>{language.t("auth.password")}<input class="block w-full rounded border p-2" name="password" type="password" autocomplete="current-password" required /></label>
      <Show when={current().captcha}>{(captcha) => <label>{language.t("auth.captcha")}<img alt={language.t("auth.captcha")} src={`data:${captcha().contentType};base64,${captcha().data}`} /><input class="block w-full rounded border p-2" name="captcha" required /></label>}</Show>
      <Show when={current().error}><p role="alert">{language.t("auth.failed")}</p></Show>
      <button class="rounded border px-3 py-2" disabled={state().phase === "submitting"} type="submit">{language.t("auth.signin")}</button>
    </form></main>}</Match>
    <Match when={state().phase === "failed"}><main class="grid min-h-screen place-content-center gap-3"><p role="alert">{language.t("auth.unavailable")}</p><button onClick={() => { setState({ phase: "checking" }); void verify(true) }}>{language.t("usage.retry")}</button></main></Match>
    <Match when={state().phase === "checking"}><main class="grid min-h-screen place-items-center" role="status">{language.t("auth.checking")}</main></Match>
  </Switch>
}
