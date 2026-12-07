import { For, Show, createResource, createSignal, onCleanup, untrack } from "solid-js"
import { Button } from "@opencode/ui/button"
import { useLanguage } from "@/runtime/i18n/language"
import { withBasePath } from "@/runtime/platform/base-path"
import { SettingsRow } from "./row"

type User = { id: string; username: string; isAdmin: boolean; disabled: boolean }
const adminPath = "/api/v1/admin/user"

export function AccountSettings() {
  const language = useLanguage()
  const abort = new AbortController()
  onCleanup(() => abort.abort())
  const request = (path: string, method = "GET", body?: unknown) => fetch(withBasePath(path), {
    method, credentials: "same-origin", cache: "no-store", signal: abort.signal,
    ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  })
  const [account] = createResource(async (): Promise<User | undefined> => {
    const config = await request("/api/v1/ui/config")
    if (!config.ok || ((await config.json()) as { noAuth?: boolean }).noAuth) return
    const response = await request("/api/v1/user/info")
    return response.ok ? ((await response.json()) as { user: User }).user : undefined
  })
  const [panel, setPanel] = createSignal<"profile" | "admin">()
  const [page, setPage] = createSignal(1)
  const [users, { refetch }] = createResource(() => account()?.isAdmin && panel() === "admin" && page(), async (page) => {
    const response = await request(`${adminPath}/list?includeDisabled=true&page=${page}`)
    if (!response.ok) throw new Error(language.t("auth.actionFailed"))
    return await response.json() as { items: User[]; total: number; size: number }
  })
  const [result, setResult] = createSignal<"busy" | "failed" | "saved">()
  async function action(path: string, method: string, body?: unknown, after?: () => void) {
    if (result() === "busy") return
    setResult("busy")
    try {
      const response = await request(path, method, body)
      if (!response.ok) return void setResult("failed")
      setResult("saved")
      after?.()
    } catch {
      if (!abort.signal.aborted) setResult("failed")
    }
  }
  const change = (path: string) => (event: SubmitEvent & { currentTarget: HTMLFormElement }) => {
    event.preventDefault()
    const form = event.currentTarget
    const fields = Object.fromEntries(new FormData(form))
    void action(path, "POST", fields, () => untrack(() => { form.reset(); if (panel() === "admin") void refetch() }))
  }
  const operate = (op: string, user: User, body?: unknown) => {
    if (window.confirm(language.t("auth.confirm"))) {
      void action(`${adminPath}/${op}/${encodeURIComponent(user.id)}`, "POST", body, () => void refetch())
    }
  }
  return <Show when={account()}>{(me) => <>
    <SettingsRow title={language.t("auth.account")} description={me().username}>
      <div class="flex gap-2">
        <Button variant="outline" onClick={() => setPanel(panel() === "profile" ? undefined : "profile")}>{language.t("auth.profile")}</Button>
        <Show when={me().isAdmin}><Button variant="outline" onClick={() => setPanel(panel() === "admin" ? undefined : "admin")}>{language.t("auth.admin")}</Button></Show>
        <Button variant="outline" disabled={result() === "busy"} onClick={() => void action("/api/v1/user/browser-session", "DELETE", undefined, () => location.reload())}>{language.t("auth.signout")}</Button>
      </div>
    </SettingsRow>
    <Show when={panel() === "profile"}><form class="flex flex-wrap gap-2 p-3" onSubmit={change("/api/v1/user/browser-password")}>
      <input name="password" type="password" autocomplete="current-password" placeholder={language.t("auth.currentPassword")} aria-label={language.t("auth.currentPassword")} required />
      <input name="passwordNew" type="password" autocomplete="new-password" placeholder={language.t("auth.newPassword")} aria-label={language.t("auth.newPassword")} minlength={8} required />
      <Button type="submit" variant="outline" disabled={result() === "busy"}>{language.t("auth.changePassword")}</Button>
    </form></Show>
    <Show when={panel() === "admin" && me().isAdmin}>
      <form class="flex flex-wrap gap-2 p-3" onSubmit={change(`${adminPath}/create`)}>
        <input name="username" placeholder={language.t("auth.username")} aria-label={language.t("auth.username")} required />
        <input name="password" type="password" autocomplete="new-password" placeholder={language.t("auth.newPassword")} aria-label={language.t("auth.newPassword")} minlength={8} required />
        <Button type="submit" variant="outline" disabled={result() === "busy"}>{language.t("auth.createUser")}</Button>
      </form>
      <Show when={users.loading}><p role="status">{language.t("auth.checking")}</p></Show>
      <Show when={!!users.error}><p role="alert">{language.t("auth.actionFailed")}</p><Button onClick={() => void refetch()}>{language.t("usage.retry")}</Button></Show>
      <Show when={!users.error && users.latest}>{(list) => <>
        <For each={list().items}>{(user) => <SettingsRow title={user.username} description={user.isAdmin ? language.t("auth.adminRole") : language.t("auth.memberRole")}>
          <div class="flex flex-wrap gap-2">
            <Button variant="outline" disabled={result() === "busy"} onClick={() => operate(user.disabled ? "enable" : "disable", user)}>{language.t(user.disabled ? "auth.enable" : "auth.disable")}</Button>
            <Button variant="outline" disabled={result() === "busy"} onClick={() => operate(user.isAdmin ? "revoke-admin" : "grant-admin", user)}>{language.t(user.isAdmin ? "auth.revokeAdmin" : "auth.grantAdmin")}</Button>
            <form class="flex gap-2" onSubmit={(event) => {
              event.preventDefault()
              const form = event.currentTarget
              const password = new FormData(form).get("password")
              if (typeof password !== "string" || password.length < 8) return
              operate("password-reset", user, { password })
              form.reset()
            }}><input name="password" type="password" autocomplete="new-password" aria-label={language.t("auth.newPassword")} minlength={8} required />
            <Button type="submit" variant="outline" disabled={result() === "busy"}>{language.t("auth.resetPassword")}</Button></form>
            <Button variant="outline" disabled={result() === "busy"} onClick={() => operate("delete", user)}>{language.t("auth.deleteUser")}</Button>
          </div>
        </SettingsRow>}</For>
        <div class="flex gap-2 p-3">
          <Button variant="outline" disabled={page() === 1 || users.loading} onClick={() => setPage(page() - 1)}>{language.t("auth.previous")}</Button>
          <Button variant="outline" disabled={page() * list().size >= list().total || users.loading} onClick={() => setPage(page() + 1)}>{language.t("auth.next")}</Button>
        </div>
      </>}</Show>
    </Show>
    <Show when={result() === "failed"}><p role="alert">{language.t("auth.actionFailed")}</p></Show>
    <Show when={result() === "saved"}><p role="status">{language.t("auth.saved")}</p></Show>
  </>}</Show>
}
