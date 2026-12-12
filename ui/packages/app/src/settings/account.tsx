import { For, Show, createSignal, onCleanup, onMount } from "solid-js"
import { keepPreviousData, useQuery } from "@tanstack/solid-query"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Menu } from "@opencode/ui/menu"
import { TextInput } from "@opencode/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"
import { withBasePath } from "@/runtime/platform/base-path"
import { showToast } from "@/shell/notifications/toast"
import { SettingsList } from "./list"
import { SettingsRow } from "./row"

type User = { id: string; username: string; isAdmin: boolean; disabled: boolean }
const adminPath = "/api/v1/admin/user"

async function apiJson(path: string, method = "GET", body?: unknown, signal?: AbortSignal) {
  const response = await fetch(withBasePath(path), {
    method,
    credentials: "same-origin",
    cache: "no-store",
    signal,
    ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  })
  if (response.status === 401 && typeof window !== "undefined") {
    window.dispatchEvent(new Event("pinecode:unauthorized"))
  }
  return response
}

async function parseError(response: Response, fallback: string): Promise<string> {
  try {
    const data = (await response.json()) as {
      detail?: unknown
      message?: unknown
      errors?: Array<{ message?: unknown }>
    }
    if (typeof data.detail === "string" && data.detail.trim()) return data.detail.trim()
    if (typeof data.message === "string" && data.message.trim()) return data.message.trim()
    const first = data.errors?.[0]?.message
    if (typeof first === "string" && first.trim()) return first.trim()
  } catch {
    // Non-JSON response
  }
  return fallback
}

function DialogChangePassword() {
  const dialog = useDialog()
  const language = useLanguage()
  const [currentPassword, setCurrentPassword] = createSignal("")
  const [newPassword, setNewPassword] = createSignal("")
  const [confirmPassword, setConfirmPassword] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal("")

  const submit = async (event: SubmitEvent) => {
    event.preventDefault()
    if (busy()) return
    if (newPassword() !== confirmPassword()) {
      setError(language.t("auth.passwordMismatch"))
      return
    }
    setBusy(true)
    setError("")
    try {
      const response = await apiJson("/api/v1/user/browser-password", "POST", {
        password: currentPassword(),
        passwordNew: newPassword(),
      })
      if (!response.ok) {
        setError(await parseError(response, language.t("auth.actionFailed")))
        return
      }
      showToast({ variant: "success", title: language.t("auth.saved") })
      dialog.close()
    } catch {
      setError(language.t("auth.actionFailed"))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog fit>
      <form class="flex min-h-0 w-full flex-1 flex-col" onSubmit={submit}>
        <DialogHeader>
          <DialogTitleGroup title={language.t("auth.changePassword")} />
        </DialogHeader>
        <DialogBody>
          <div class="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 pb-2" data-scrollable>
            <Field>
              <Field.Label>{language.t("auth.currentPassword")}</Field.Label>
              <TextInput
                class="!w-full min-w-0"
                type="password"
                autocomplete="current-password"
                value={currentPassword()}
                onInput={(e) => setCurrentPassword(e.currentTarget.value)}
                required
              />
            </Field>
            <Field>
              <Field.Label>{language.t("auth.newPassword")}</Field.Label>
              <TextInput
                class="!w-full min-w-0"
                type="password"
                autocomplete="new-password"
                minLength={8}
                value={newPassword()}
                onInput={(e) => setNewPassword(e.currentTarget.value)}
                required
              />
            </Field>
            <Field>
              <Field.Label>{language.t("auth.confirmPassword")}</Field.Label>
              <TextInput
                class="!w-full min-w-0"
                type="password"
                autocomplete="new-password"
                minLength={8}
                value={confirmPassword()}
                onInput={(e) => setConfirmPassword(e.currentTarget.value)}
                required
              />
            </Field>
            <Show when={error()}>
              {(msg) => <p role="alert" class="m-0 text-12-regular text-v2-state-fg-danger">{msg()}</p>}
            </Show>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="ghost-muted" onClick={() => dialog.close()}>
            {language.t("common.cancel")}
          </Button>
          <Button type="submit" variant="submit" disabled={busy()}>
            {language.t("common.save")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  )
}

function DialogResetUserPassword(props: { user: User; onDone: () => void }) {
  const dialog = useDialog()
  const language = useLanguage()
  const [password, setPassword] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal("")

  const submit = async (event: SubmitEvent) => {
    event.preventDefault()
    if (busy()) return
    setBusy(true)
    setError("")
    try {
      const response = await apiJson(`${adminPath}/password-reset/${encodeURIComponent(props.user.id)}`, "POST", {
        password: password(),
      })
      if (!response.ok) {
        setError(await parseError(response, language.t("auth.actionFailed")))
        return
      }
      showToast({ variant: "success", title: language.t("auth.saved") })
      props.onDone()
      dialog.close()
    } catch {
      setError(language.t("auth.actionFailed"))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog fit>
      <form class="flex min-h-0 w-full flex-1 flex-col" onSubmit={submit}>
        <DialogHeader>
          <DialogTitleGroup title={language.t("auth.resetPasswordTitle", { username: props.user.username })} />
        </DialogHeader>
        <DialogBody>
          <div class="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 pb-2" data-scrollable>
            <Field>
              <Field.Label>{language.t("auth.newPassword")}</Field.Label>
              <TextInput
                class="!w-full min-w-0"
                type="password"
                autocomplete="new-password"
                minLength={8}
                value={password()}
                onInput={(e) => setPassword(e.currentTarget.value)}
                required
              />
            </Field>
            <Show when={error()}>
              {(msg) => <p role="alert" class="m-0 text-12-regular text-v2-state-fg-danger">{msg()}</p>}
            </Show>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="ghost-muted" onClick={() => dialog.close()}>
            {language.t("common.cancel")}
          </Button>
          <Button type="submit" variant="submit" disabled={busy()}>
            {language.t("auth.resetPassword")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  )
}

function DialogDeleteUser(props: { user: User; onDeleted: () => void }) {
  const dialog = useDialog()
  const language = useLanguage()
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal("")

  const confirm = async () => {
    if (busy()) return
    setBusy(true)
    setError("")
    try {
      const response = await apiJson(`${adminPath}/delete/${encodeURIComponent(props.user.id)}`, "POST")
      if (!response.ok) {
        setError(await parseError(response, language.t("auth.actionFailed")))
        return
      }
      showToast({ variant: "success", title: language.t("auth.saved") })
      props.onDeleted()
      dialog.close()
    } catch {
      setError(language.t("auth.actionFailed"))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("auth.deleteConfirmTitle", { username: props.user.username })}
          description={language.t("auth.deleteConfirmDescription")}
        />
      </DialogHeader>
      <Show when={error()}>
        {(msg) => (
          <DialogBody>
            <p role="alert" class="m-0 text-12-regular text-v2-state-fg-danger">{msg()}</p>
          </DialogBody>
        )}
      </Show>
      <DialogFooter>
        <Button type="button" variant="neutral" onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button type="button" variant="danger" disabled={busy()} onClick={() => void confirm()}>
          {language.t("auth.deleteUser")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

function DialogAccountManager() {
  const dialog = useDialog()
  const language = useLanguage()

  const [page, setPage] = createSignal(1)
  const [username, setUsername] = createSignal("")
  const [password, setPassword] = createSignal("")
  const [busy, setBusy] = createSignal(false)

  const users = useQuery(() => {
    const currentPage = page()
    return {
      queryKey: ["workbench-admin-users", currentPage] as const,
      queryFn: async ({ signal }) => {
        const response = await apiJson(`${adminPath}/list?includeDisabled=true&page=${currentPage}`, "GET", undefined, signal)
        if (!response.ok) throw new Error(await parseError(response, language.t("auth.actionFailed")))
        return (await response.json()) as { items: User[]; total: number; size: number }
      },
      placeholderData: keepPreviousData,
      retry: false,
      refetchOnMount: "always" as const,
    }
  })

  const createAccount = async (event: SubmitEvent) => {
    event.preventDefault()
    if (busy()) return
    setBusy(true)
    try {
      const response = await apiJson(`${adminPath}/create`, "POST", {
        username: username().trim(),
        password: password(),
      })
      if (!response.ok) {
        showToast({ variant: "error", title: await parseError(response, language.t("auth.actionFailed")) })
        return
      }
      setUsername("")
      setPassword("")
      showToast({ variant: "success", title: language.t("auth.saved") })
      void users.refetch()
    } catch {
      showToast({ variant: "error", title: language.t("auth.actionFailed") })
    } finally {
      setBusy(false)
    }
  }

  const toggleDisabled = async (user: User) => {
    if (busy()) return
    setBusy(true)
    try {
      const op = user.disabled ? "enable" : "disable"
      const response = await apiJson(`${adminPath}/${op}/${encodeURIComponent(user.id)}`, "POST")
      if (!response.ok) {
        showToast({ variant: "error", title: await parseError(response, language.t("auth.actionFailed")) })
        return
      }
      showToast({ variant: "success", title: language.t("auth.saved") })
      void users.refetch()
    } catch {
      showToast({ variant: "error", title: language.t("auth.actionFailed") })
    } finally {
      setBusy(false)
    }
  }

  const usersData = () => (users.isPending ? undefined : users.data)

  const totalPages = () => {
    const list = usersData()
    if (!list || list.size <= 0) return 1
    return Math.max(1, Math.ceil(list.total / list.size))
  }

  return (
    <Dialog size="large">
      <DialogHeader>
        <DialogTitleGroup title={language.t("auth.admin")} />
      </DialogHeader>
      <DialogBody>
        <div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4" data-scrollable>
        <form class="flex flex-wrap items-end gap-2" onSubmit={createAccount}>
          <Field class="min-w-0 basis-full flex-1 sm:basis-0 sm:min-w-[160px]">
            <Field.Label>{language.t("auth.newUsername")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              value={username()}
              onInput={(e) => setUsername(e.currentTarget.value)}
              minLength={2}
              required
            />
          </Field>
          <Field class="min-w-0 basis-full flex-1 sm:basis-0 sm:min-w-[160px]">
            <Field.Label>{language.t("auth.newPassword")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              type="password"
              autocomplete="new-password"
              value={password()}
              onInput={(e) => setPassword(e.currentTarget.value)}
              minLength={8}
              required
            />
          </Field>
          <Button type="submit" variant="submit" class="w-full justify-center sm:w-auto" disabled={busy()}>
            {language.t("auth.createUser")}
          </Button>
        </form>

        <Show when={users.isFetching && !usersData()}>
          <div class="flex items-center justify-center gap-2 py-6 text-13-regular text-v2-text-text-muted">
            <Loader />
            <span>{language.t("auth.checking")}</span>
          </div>
        </Show>

        <Show when={Boolean(users.error)}>
          <div class="flex items-center justify-between rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger">
            <span>{users.error instanceof Error ? users.error.message : language.t("auth.actionFailed")}</span>
            <Button size="small" variant="outline" onClick={() => void users.refetch()}>
              {language.t("usage.retry")}
            </Button>
          </div>
        </Show>

        <Show when={!users.error && usersData()}>
          {(list) => (
            <div class="flex flex-col gap-3">
              <SettingsList>
                <For each={list().items}>
                  {(user) => (
                    <SettingsRow
                      title={
                        <span class="inline-flex items-center gap-2">
                          <span>{user.username}</span>
                          <Badge variant={user.disabled ? "danger" : "subtle"}>
                            {user.disabled ? language.t("auth.disabledStatus") : language.t("auth.memberRole")}
                          </Badge>
                        </span>
                      }
                    >
                      <Menu gutter={4} modal={false} placement="bottom-end">
                        <Menu.Trigger
                          as={IconButton}
                          variant="ghost-muted"
                          size="small"
                          aria-label={user.username}
                          icon={<Icon name="outline-dots" />}
                        />
                        <Menu.Portal>
                          <Menu.Content class="min-w-[150px]">
                            <Menu.Item onSelect={() => void toggleDisabled(user)}>
                              {language.t(user.disabled ? "auth.enable" : "auth.disable")}
                            </Menu.Item>
                            <Menu.Item
                              onSelect={() =>
                                dialog.show(() => (
                                  <DialogResetUserPassword user={user} onDone={() => void users.refetch()} />
                                ))
                              }
                            >
                              {language.t("auth.resetPassword")}
                            </Menu.Item>
                            <Menu.Separator />
                            <Menu.Item
                              class="text-v2-state-fg-danger"
                              onSelect={() =>
                                dialog.show(() => (
                                  <DialogDeleteUser user={user} onDeleted={() => void users.refetch()} />
                                ))
                              }
                            >
                              {language.t("auth.deleteUser")}
                            </Menu.Item>
                          </Menu.Content>
                        </Menu.Portal>
                      </Menu>
                    </SettingsRow>
                  )}
                </For>
              </SettingsList>

              <div class="flex flex-wrap items-center justify-between gap-2 text-12-regular text-v2-text-text-muted">
                <span>
                  {language.t("auth.pageSummary", {
                    page: page(),
                    pages: totalPages(),
                    total: list().total,
                  })}
                </span>
                <div class="flex items-center gap-2">
                  <Button
                    size="small"
                    variant="outline"
                    disabled={page() <= 1 || users.isFetching}
                    onClick={() => setPage((p) => Math.max(1, p - 1))}
                  >
                    {language.t("auth.previous")}
                  </Button>
                  <Button
                    size="small"
                    variant="outline"
                    disabled={page() >= totalPages() || users.isFetching}
                    onClick={() => setPage((p) => p + 1)}
                  >
                    {language.t("auth.next")}
                  </Button>
                </div>
              </div>
            </div>
          )}
        </Show>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button type="button" variant="neutral" onClick={() => dialog.close()}>
          {language.t("common.close")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

let cachedAccount: User | undefined

export function AccountSettings() {
  const dialog = useDialog()
  const language = useLanguage()
  const abort = new AbortController()
  onCleanup(() => abort.abort())

  const [signingOut, setSigningOut] = createSignal(false)
  // Avoid createResource here: SettingsGeneral mounts inside the root Suspense
  // boundary, so reading a pending resource blanks the whole settings screen
  // every time the user switches back to the Preferences tab.
  const [account, setAccount] = createSignal<User | undefined>(cachedAccount)

  onMount(() => {
    void (async () => {
      try {
        const config = await apiJson("/api/v1/ui/config", "GET", undefined, abort.signal)
        if (!config.ok || ((await config.json()) as { noAuth?: boolean }).noAuth) {
          cachedAccount = undefined
          setAccount(undefined)
          return
        }
        const response = await apiJson("/api/v1/user/info", "GET", undefined, abort.signal)
        const next = response.ok ? ((await response.json()) as { user: User }).user : undefined
        cachedAccount = next
        setAccount(next)
      } catch {
        // Ignore aborts and transient network errors while switching tabs.
      }
    })()
  })

  const signout = async () => {
    if (signingOut()) return
    setSigningOut(true)
    try {
      const response = await apiJson("/api/v1/user/browser-session", "DELETE")
      if (!response.ok) {
        showToast({ variant: "error", title: await parseError(response, language.t("auth.actionFailed")) })
        return
      }
      cachedAccount = undefined
      location.reload()
    } catch {
      showToast({ variant: "error", title: language.t("auth.actionFailed") })
    } finally {
      setSigningOut(false)
    }
  }

  return (
    <Show when={account()}>
      {(me) => (
        <SettingsRow title={language.t("auth.account")} description={me().username}>
          <div class="flex flex-wrap items-center gap-2">
            <Button size="small" variant="outline" onClick={() => dialog.show(() => <DialogChangePassword />)}>
              {language.t("auth.profile")}
            </Button>
            <Button size="small" variant="outline" onClick={() => dialog.show(() => <DialogAccountManager />)}>
              {language.t("auth.admin")}
            </Button>
            <Button size="small" variant="ghost-danger" disabled={signingOut()} onClick={() => void signout()}>
              {language.t("auth.signout")}
            </Button>
          </div>
        </SettingsRow>
      )}
    </Show>
  )
}
