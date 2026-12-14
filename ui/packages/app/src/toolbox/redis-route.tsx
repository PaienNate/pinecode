import { Title } from "@solidjs/meta"
import { useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { createSignal, For, Show } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { EmbeddedVueFrame } from "./embedded-frame"
import { ToolboxToolIcon, useToolboxFavicon } from "./icons"
import { usePrimaryServerApi, useToolboxSettings } from "./use-toolbox"

type AIPolicy = "readonly" | "ask-write" | "allow-all" | "deny"

type RedisConnItem = {
  id: string
  name: string
  addr: string
  username: string
  hasPassword: boolean
  db: number
  useTls: boolean
  insecureSkipVerify: boolean
  aiPolicy: AIPolicy
  note: string
}

type FormState = {
  id: string
  name: string
  addr: string
  username: string
  password: string
  clearPassword: boolean
  hasPassword: boolean
  db: number
  useTls: boolean
  insecureSkipVerify: boolean
  aiPolicy: AIPolicy
  note: string
}

const EMPTY_FORM: FormState = {
  id: "",
  name: "",
  addr: "127.0.0.1:6379",
  username: "",
  password: "",
  clearPassword: false,
  hasPassword: false,
  db: 0,
  useTls: false,
  insecureSkipVerify: false,
  aiPolicy: "ask-write",
  note: "",
}

export default function RedisRoute() {
  useToolboxFavicon("redis")
  const language = useLanguage()
  const t = language.t
  const toolbox = useToolboxSettings()
  const queryClient = useQueryClient()
  const { serverKey, api } = usePrimaryServerApi()

  const [drawerOpen, setDrawerOpen] = createSignal(false)
  const [reloadKey, setReloadKey] = createSignal(0)
  const [form, setForm] = createStore<FormState>({ ...EMPTY_FORM })
  const [testState, setTestState] = createSignal<{ ok: boolean; text: string } | undefined>()
  const [formError, setFormError] = createSignal<string | undefined>()

  const queryKey = () => ["redis.connections", serverKey()] as const

  const connectionsQuery = useQuery(() => {
    const client = api()
    return {
      queryKey: queryKey(),
      enabled: Boolean(client) && toolbox.settings().redis,
      queryFn: async (): Promise<RedisConnItem[]> => {
        if (!client) return []
        const res = await client.redis.connection.list()
        return res.data ?? []
      },
    }
  })

  const connections = () => (connectionsQuery.isPending ? [] : (connectionsQuery.data ?? []))

  const saveMutation = useMutation(() => ({
    mutationFn: async () => {
      const client = api()
      if (!client) throw new Error("server is not connected")
      const addr = form.addr.trim()
      if (!addr) throw new Error(t("redis.errorAddrRequired"))
      if (form.id) {
        return client.redis.connection.update({
          id: form.id,
          name: form.name.trim(),
          addr,
          username: form.username.trim(),
          password: form.password || undefined,
          clearPassword: form.clearPassword,
          db: Number.isFinite(form.db) ? form.db : 0,
          useTls: form.useTls,
          insecureSkipVerify: form.insecureSkipVerify,
          aiPolicy: form.aiPolicy,
          note: form.note.trim(),
        })
      }
      return client.redis.connection.create({
        name: form.name.trim(),
        addr,
        username: form.username.trim(),
        password: form.password || undefined,
        db: Number.isFinite(form.db) ? form.db : 0,
        useTls: form.useTls,
        insecureSkipVerify: form.insecureSkipVerify,
        aiPolicy: form.aiPolicy,
        note: form.note.trim(),
      })
    },
    onSuccess: async () => {
      setFormError(undefined)
      setTestState(undefined)
      setForm({ ...EMPTY_FORM })
      await queryClient.invalidateQueries({ queryKey: queryKey() })
      setReloadKey((k) => k + 1)
    },
    onError: (err) => {
      setFormError(err instanceof Error ? err.message : String(err))
    },
  }))

  const deleteMutation = useMutation(() => ({
    mutationFn: async (id: string) => {
      const client = api()
      if (!client) throw new Error("server is not connected")
      await client.redis.connection.delete({ id })
    },
    onSuccess: async () => {
      if (form.id) setForm({ ...EMPTY_FORM })
      await queryClient.invalidateQueries({ queryKey: queryKey() })
      setReloadKey((k) => k + 1)
    },
  }))

  const testMutation = useMutation(() => ({
    mutationFn: async () => {
      const client = api()
      if (!client) throw new Error("server is not connected")
      return client.redis.connection.test({
        id: form.id || undefined,
        name: form.name.trim(),
        addr: form.addr.trim(),
        username: form.username.trim(),
        password: form.password || undefined,
        db: Number.isFinite(form.db) ? form.db : 0,
        useTls: form.useTls,
        insecureSkipVerify: form.insecureSkipVerify,
      })
    },
    onSuccess: (res) => {
      if (res.ok) {
        const ver = res.serverVersion ? ` · Redis ${res.serverVersion}` : ""
        setTestState({ ok: true, text: `${t("redis.testSuccess")} (${Math.round(res.latencyMs)} ms${ver})` })
      } else {
        setTestState({ ok: false, text: res.error || t("redis.testFailed") })
      }
    },
    onError: (err) => {
      setTestState({ ok: false, text: err instanceof Error ? err.message : String(err) })
    },
  }))

  const startCreate = () => {
    setForm({ ...EMPTY_FORM })
    setTestState(undefined)
    setFormError(undefined)
  }

  const startEdit = (conn: RedisConnItem) => {
    setForm({
      id: conn.id,
      name: conn.name,
      addr: conn.addr,
      username: conn.username,
      password: "",
      clearPassword: false,
      hasPassword: conn.hasPassword,
      db: conn.db,
      useTls: conn.useTls,
      insecureSkipVerify: conn.insecureSkipVerify,
      aiPolicy: conn.aiPolicy,
      note: conn.note,
    })
    setTestState(undefined)
    setFormError(undefined)
  }

  const policyLabel = (policy: AIPolicy) => {
    switch (policy) {
      case "readonly":
        return t("redis.policyReadOnly")
      case "allow-all":
        return t("redis.policyAllowAll")
      case "deny":
        return t("redis.policyDeny")
      default:
        return t("redis.policyAskWrite")
    }
  }

  return (
    <section class="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden bg-v2-background-bg-base">
      <Title>{`${t("redis.title")} · PineCode`}</Title>

      <Show
        when={toolbox.settings().redis}
        fallback={
          <div class="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
            <div class="text-base font-medium text-v2-text-text-base">{t("redis.disabledTitle")}</div>
            <p class="max-w-md text-xs leading-relaxed text-v2-text-text-muted">{t("redis.disabledDesc")}</p>
            <button
              type="button"
              disabled={toolbox.isSaving()}
              onClick={() => void toolbox.update({ redis: true })}
              class="rounded-md border border-v2-state-border-info bg-v2-state-bg-info px-3.5 py-1.5 text-xs font-medium text-v2-state-fg-info transition-opacity hover:opacity-90 disabled:opacity-50"
            >
              {t("redis.enableButton")}
            </button>
          </div>
        }
      >
        <header class="flex shrink-0 items-center justify-between gap-2 border-b border-border-weak-base bg-v2-background-bg-deep px-3 py-1.5">
          <div class="flex min-w-0 items-center gap-2">
            <ToolboxToolIcon kind="redis" size="sm" />
            <span class="text-xs font-semibold text-v2-text-text-base">{t("redis.title")}</span>
            <span class="rounded border border-v2-state-border-success bg-v2-state-bg-success px-1.5 py-0.5 font-mono text-[10px] text-v2-state-fg-success">
              AI · pinecode-redis
            </span>
            <span class="hidden text-[11px] text-v2-text-text-muted sm:inline">
              {t("redis.connectionCount", { count: String(connections().length) })}
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <button
              type="button"
              onClick={() => setDrawerOpen((v) => !v)}
              class="rounded border border-border-weak-base bg-v2-background-bg-base px-2.5 py-1 text-xs font-medium text-v2-text-text-base hover:bg-surface-base-hover"
            >
              {drawerOpen() ? t("redis.closeConnections") : t("redis.manageConnections")}
            </button>
            <button
              type="button"
              onClick={() => setReloadKey((k) => k + 1)}
              class="rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-xs text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
            >
              {t("redis.reloadFrame")}
            </button>
          </div>
        </header>

        <div class="relative flex min-h-0 flex-1 flex-row overflow-hidden">
          <EmbeddedVueFrame src="/redisui/" title={t("redis.title")} reloadKey={reloadKey()} />

          <Show when={drawerOpen()}>
            <aside class="flex h-full w-full max-w-md shrink-0 flex-col overflow-y-auto border-l border-border-weak-base bg-v2-background-bg-layer-01 p-3.5">
              <div class="mb-3 flex items-center justify-between">
                <div class="text-sm font-medium text-v2-text-text-base">{t("redis.manageConnections")}</div>
                <button
                  type="button"
                  onClick={startCreate}
                  class="rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-0.5 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
                >
                  + {t("redis.addConnection")}
                </button>
              </div>

              <Show
                when={connections().length > 0}
                fallback={
                  <div class="mb-3 rounded-lg border border-dashed border-border-weak-base bg-v2-background-bg-base p-3 text-xs text-v2-text-text-muted">
                    {t("redis.emptyConnections")}
                  </div>
                }
              >
                <div class="mb-3 flex flex-col gap-1.5">
                  <For each={connections()}>
                    {(conn) => (
                      <div
                        class="flex items-center justify-between gap-2 rounded-lg border border-border-weak-base bg-v2-background-bg-base px-2.5 py-2"
                        classList={{ "border-v2-state-border-info": form.id === conn.id }}
                      >
                        <div class="min-w-0 flex-1">
                          <div class="flex items-center gap-1.5">
                            <span class="truncate text-xs font-medium text-v2-text-text-base">{conn.name}</span>
                            <span class="rounded bg-v2-background-bg-deep px-1 py-0.5 font-mono text-[10px] text-v2-text-text-muted">
                              db{conn.db}
                            </span>
                            <Show when={conn.useTls}>
                              <span class="rounded bg-v2-state-bg-info px-1 py-0.5 text-[10px] text-v2-state-fg-info">
                                TLS
                              </span>
                            </Show>
                          </div>
                          <div class="mt-0.5 truncate font-mono text-[11px] text-v2-text-text-muted">
                            {conn.addr} · {policyLabel(conn.aiPolicy)}
                          </div>
                        </div>
                        <div class="flex shrink-0 items-center gap-1">
                          <button
                            type="button"
                            onClick={() => startEdit(conn)}
                            class="rounded px-2 py-0.5 text-xs text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
                          >
                            {t("redis.edit")}
                          </button>
                          <button
                            type="button"
                            disabled={deleteMutation.isPending}
                            onClick={() => void deleteMutation.mutateAsync(conn.id)}
                            class="rounded px-2 py-0.5 text-xs text-v2-state-fg-danger hover:bg-v2-state-bg-danger"
                          >
                            {t("redis.delete")}
                          </button>
                        </div>
                      </div>
                    )}
                  </For>
                </div>
              </Show>

              <form
                class="flex flex-col gap-2.5 rounded-lg border border-border-weak-base bg-v2-background-bg-base p-3"
                onSubmit={(e) => {
                  e.preventDefault()
                  void saveMutation.mutateAsync()
                }}
              >
                <div class="text-xs font-semibold text-v2-text-text-base">
                  {form.id ? t("redis.editConnection") : t("redis.newConnection")}
                </div>

                <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                  <span>{t("redis.fieldName")}</span>
                  <input
                    type="text"
                    value={form.name}
                    onInput={(e) => setForm("name", e.currentTarget.value)}
                    placeholder={t("redis.fieldNamePlaceholder")}
                    class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                  />
                </label>

                <div class="grid grid-cols-3 gap-2">
                  <label class="col-span-2 flex flex-col gap-1 text-xs text-v2-text-text-muted">
                    <span>{t("redis.fieldAddr")}</span>
                    <input
                      type="text"
                      required
                      value={form.addr}
                      onInput={(e) => setForm("addr", e.currentTarget.value)}
                      placeholder="127.0.0.1:6379"
                      class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 font-mono text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                    />
                  </label>
                  <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                    <span>{t("redis.fieldDB")}</span>
                    <input
                      type="number"
                      min={0}
                      max={64}
                      value={form.db}
                      onInput={(e) => setForm("db", Number.parseInt(e.currentTarget.value || "0", 10) || 0)}
                      class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 font-mono text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                    />
                  </label>
                </div>

                <div class="grid grid-cols-2 gap-2">
                  <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                    <span>{t("redis.fieldUsername")}</span>
                    <input
                      type="text"
                      value={form.username}
                      onInput={(e) => setForm("username", e.currentTarget.value)}
                      placeholder="default"
                      class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                    />
                  </label>
                  <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                    <span>{t("redis.fieldPassword")}</span>
                    <input
                      type="password"
                      value={form.password}
                      onInput={(e) => {
                        setForm("password", e.currentTarget.value)
                        if (e.currentTarget.value) setForm("clearPassword", false)
                      }}
                      placeholder={form.id && form.hasPassword ? t("redis.passwordKept") : ""}
                      class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                    />
                  </label>
                </div>

                <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                  <span>{t("redis.fieldAIPolicy")}</span>
                  <select
                    value={form.aiPolicy}
                    onChange={(e) => setForm("aiPolicy", e.currentTarget.value as AIPolicy)}
                    class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                  >
                    <option value="ask-write">{t("redis.policyAskWrite")}</option>
                    <option value="readonly">{t("redis.policyReadOnly")}</option>
                    <option value="allow-all">{t("redis.policyAllowAll")}</option>
                    <option value="deny">{t("redis.policyDeny")}</option>
                  </select>
                </label>

                <label class="flex flex-col gap-1 text-xs text-v2-text-text-muted">
                  <span>{t("redis.fieldNote")}</span>
                  <input
                    type="text"
                    value={form.note}
                    onInput={(e) => setForm("note", e.currentTarget.value)}
                    placeholder={t("redis.fieldNotePlaceholder")}
                    class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-base outline-none focus:border-v2-state-border-info"
                  />
                </label>

                <div class="flex flex-wrap items-center gap-3 pt-0.5 text-xs text-v2-text-text-muted">
                  <label class="inline-flex items-center gap-1.5">
                    <input
                      type="checkbox"
                      checked={form.useTls}
                      onChange={(e) => setForm("useTls", e.currentTarget.checked)}
                    />
                    <span>TLS</span>
                  </label>
                  <Show when={form.useTls}>
                    <label class="inline-flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={form.insecureSkipVerify}
                        onChange={(e) => setForm("insecureSkipVerify", e.currentTarget.checked)}
                      />
                      <span>{t("redis.fieldSkipVerify")}</span>
                    </label>
                  </Show>
                  <Show when={form.id && form.hasPassword}>
                    <label class="inline-flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={form.clearPassword}
                        onChange={(e) => setForm("clearPassword", e.currentTarget.checked)}
                      />
                      <span>{t("redis.clearPassword")}</span>
                    </label>
                  </Show>
                </div>

                <Show when={formError()}>
                  {(msg) => (
                    <div class="rounded border border-v2-state-border-danger bg-v2-state-bg-danger px-2.5 py-1.5 text-xs text-v2-state-fg-danger">
                      {msg()}
                    </div>
                  )}
                </Show>

                <Show when={testState()}>
                  {(st) => (
                    <div
                      class="rounded border px-2.5 py-1.5 text-xs"
                      classList={{
                        "border-v2-state-border-success bg-v2-state-bg-success text-v2-state-fg-success": st().ok,
                        "border-v2-state-border-danger bg-v2-state-bg-danger text-v2-state-fg-danger": !st().ok,
                      }}
                    >
                      {st().text}
                    </div>
                  )}
                </Show>

                <div class="flex items-center justify-end gap-2 pt-1">
                  <button
                    type="button"
                    disabled={testMutation.isPending || !form.addr.trim()}
                    onClick={() => void testMutation.mutateAsync()}
                    class="rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover disabled:opacity-50"
                  >
                    {testMutation.isPending ? t("redis.testing") : t("redis.testButton")}
                  </button>
                  <button
                    type="submit"
                    disabled={saveMutation.isPending}
                    class="rounded border border-v2-state-border-info bg-v2-state-bg-info px-3 py-1 text-xs font-medium text-v2-state-fg-info hover:opacity-90 disabled:opacity-50"
                  >
                    {saveMutation.isPending ? t("redis.saving") : t("redis.saveButton")}
                  </button>
                </div>
              </form>
            </aside>
          </Show>
        </div>
      </Show>
    </section>
  )
}
