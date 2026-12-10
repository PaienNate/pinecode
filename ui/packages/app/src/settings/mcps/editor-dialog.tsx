import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { Textarea } from "@opencode/ui/textarea"
import { useDialog } from "@opencode/ui/context/dialog"
import { type Component, For, onCleanup, onMount, Show, createMemo, createSignal, untrack } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { DialogMcpTool } from "./tool-dialog"
import {
  MCP_SCOPES,
  disabledToolsOf,
  withToolEnabled,
  type McpEditorDraft,
  type McpEditorIssue,
  type McpEditorTarget,
} from "./editor"
import {
  INITIAL_MCP_EDITOR_STATE,
  selectMcpEditorCanClose,
  selectMcpEditorCanSave,
  selectMcpEditorConflict,
  selectMcpEditorDraft,
  selectMcpEditorIssues,
  selectMcpEditorMessage,
  selectMcpEditorTools,
  selectMcpEditorPhase,
  selectMcpEditorSaving,
  transitionMcpEditor,
  type McpEditorEffect,
  type McpEditorEvent,
  type McpEditorState,
} from "./editor-machine"

const scopeLabel = {
  project: "settings.mcp.editor.scope.project",
  global: "settings.mcp.editor.scope.global",
} as const

const issueLabel = {
  "name.blank": "settings.mcp.editor.error.name.blank",
  "name.invalid": "settings.mcp.editor.error.name.invalid",
  "json.invalid": "settings.mcp.editor.error.json.invalid",
  "json.object": "settings.mcp.editor.error.json.object",
  "transport.required": "settings.mcp.editor.error.transport.required",
} as const

const TRANSPORTS = ["stdio", "http", "sse"] as const
type TransportChoice = (typeof TRANSPORTS)[number]

function isConflict(cause: unknown) {
  return typeof cause === "object" && cause !== null && (cause as { status?: unknown }).status === 409
}

function tryParseEntryObject(raw: string): Record<string, unknown> | undefined {
  try {
    const parsed = JSON.parse(raw) as unknown
    if (typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    return undefined
  }
  return undefined
}

function formatKeyValues(record: unknown, sep: string): string {
  if (!record || typeof record !== "object" || Array.isArray(record)) return ""
  return Object.entries(record as Record<string, unknown>)
    .map(([k, v]) => {
      const text = typeof v === "string" ? v : typeof v === "number" || typeof v === "boolean" ? String(v) : ""
      return `${k}${sep}${text}`
    })
    .join("\n")
}

function parseKeyValues(text: string, sep: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith("#")) continue
    const idx = trimmed.indexOf(sep)
    if (idx <= 0) continue
    const key = trimmed.slice(0, idx).trim()
    const value = trimmed.slice(idx + sep.length).trim()
    if (key) out[key] = value
  }
  return out
}

export const DialogMcpEditor: Component<{
  target: McpEditorTarget
  directory: string
  onSaved?: (target: McpEditorTarget) => void
}> = (props) => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const dialog = useDialog()

  const [state, setState] = createSignal<McpEditorState>(INITIAL_MCP_EDITOR_STATE)
  const [mode, setMode] = createSignal<"form" | "json">("form")
  const [modeHint, setModeHint] = createSignal("")
  const [headersDraft, setHeadersDraft] = createSignal("")
  const [argsDraft, setArgsDraft] = createSignal("")
  const [envDraft, setEnvDraft] = createSignal("")
  const runs = new Map<number, AbortController>()

  const syncFormTextDrafts = (entry: Record<string, unknown> | undefined) => {
    setHeadersDraft(formatKeyValues(entry?.headers, ": "))
    setArgsDraft(
      Array.isArray(entry?.args)
        ? (entry.args as unknown[])
            .filter((item): item is string | number | boolean => typeof item === "string" || typeof item === "number" || typeof item === "boolean")
            .map(String)
            .join("\n")
        : "",
    )
    setEnvDraft(formatKeyValues(entry?.env, "="))
  }

  const dispatch = (event: McpEditorEvent) => {
    const previous = untrack(state)
    const result = transitionMcpEditor(previous, event)

    if (result.state !== previous) setState(() => result.state)
    result.effects.forEach(run)
  }

  const run = (effect: McpEditorEffect) => {
    if (effect.type === "close") {
      dialog.close()
      return
    }
    if (effect.type === "refresh") {
      props.onSaved?.(props.target)
      return
    }

    const attempt = effect.attempt
    const controller = new AbortController()
    runs.set(attempt, controller)
    const location = { directory: props.directory }
    const lost = () => controller.signal.aborted
    const failure = (cause: unknown) => formatServerError(cause, language.t)

    if (effect.type === "load") {
      void serverSdk.api.mcp.server
        .get({ server: effect.server, location }, { signal: controller.signal })
        .then(
          (response) => {
            if (lost()) return
            dispatch({ type: "load.succeeded", attempt, detail: response.data })
            syncFormTextDrafts(tryParseEntryObject(selectMcpEditorDraft(untrack(state))?.json ?? ""))
          },
          (cause) => {
            if (lost()) return
            dispatch({ type: "load.failed", attempt, message: failure(cause) })
          },
        )
        .finally(() => runs.delete(attempt))
      return
    }

    void serverSdk.api.mcp.server
      .set(
        {
          server: effect.server,
          scope: effect.scope,
          fingerprint: effect.fingerprint,
          location,
          ...effect.body,
        },
        { signal: controller.signal },
      )
      .then(
        () => {
          if (lost()) return
          dispatch({ type: "save.succeeded", attempt })
        },
        (cause) => {
          if (lost()) return
          dispatch({ type: "save.failed", attempt, message: failure(cause), conflict: isConflict(cause) })
        },
      )
      .finally(() => runs.delete(attempt))
  }

  onMount(() => {
    dispatch({ type: "opened", target: props.target })
    syncFormTextDrafts(tryParseEntryObject(selectMcpEditorDraft(untrack(state))?.json ?? ""))
  })
  onCleanup(() => {
    runs.forEach((controller) => controller.abort())
    runs.clear()
    dispatch({ type: "disposed" })
  })

  const phase = () => selectMcpEditorPhase(state())
  const draft = () => selectMcpEditorDraft(state())
  const tools = () => selectMcpEditorTools(state())
  const issues = () => selectMcpEditorIssues(state())
  const message = () => selectMcpEditorMessage(state())
  const conflict = () => selectMcpEditorConflict(state())
  const saving = () => selectMcpEditorSaving(state())
  const canSave = () => selectMcpEditorCanSave(state())
  const canClose = () => selectMcpEditorCanClose(state())
  const editing = () => props.target.kind === "edit"

  const change = (patch: Partial<McpEditorDraft>) => {
    const current = draft()
    if (!current) return
    dispatch({ type: "draft.changed", draft: { ...current, ...patch } })
  }

  const parsedEntry = createMemo(() => tryParseEntryObject(draft()?.json ?? ""))

  const currentTransport = createMemo<TransportChoice>(() => {
    const obj = parsedEntry()
    if (!obj) return "stdio"
    const raw = typeof obj.type === "string" ? obj.type : typeof obj.url === "string" ? "http" : "stdio"
    if (raw === "sse" || raw === "http" || raw === "stdio") return raw
    if (raw === "streamable-http" || raw === "remote") return "http"
    return "stdio"
  })

  const mutateEntry = (updater: (entry: Record<string, unknown>) => void) => {
    const base = { ...(parsedEntry() ?? { type: "stdio" }) }
    updater(base)
    change({ json: JSON.stringify(base, null, 2) })
  }

  const switchMode = (next: "form" | "json") => {
    if (next === "form") {
      const parsed = parsedEntry()
      if (!parsed) {
        setModeHint(language.t("settings.mcp.editor.form.invalidJson"))
        return
      }
      syncFormTextDrafts(parsed)
    }
    setModeHint("")
    setMode(next)
  }

  const issueOf = (issue: McpEditorIssue) => (issues().includes(issue) ? language.t(issueLabel[issue]) : undefined)
  const serverName = () => (props.target.kind === "edit" ? props.target.name : "")
  const entryIssue = () =>
    issueOf("json.invalid") ?? issueOf("json.object") ?? issueOf("transport.required")

  const modeBtnClass = (active: boolean) =>
    `rounded-md px-2.5 py-1 text-12-medium transition-colors ${
      active
        ? "bg-v2-background-bg-base text-v2-text-text-strong shadow-xs"
        : "text-v2-text-text-muted hover:text-v2-text-text-base"
    }`

  return (
    <Dialog size="x-large" preventBackdropDismiss={!canClose()}>
      <DialogHeader hideClose={!canClose()} closeLabel={language.t("common.close")}>
        <DialogTitleGroup
          title={language.t(editing() ? "settings.mcp.editor.title.edit" : "settings.mcp.editor.title.new")}
          description={language.t(
            editing() ? "settings.mcp.editor.description.edit" : "settings.mcp.editor.description.new",
          )}
        />
      </DialogHeader>

      <DialogBody>
        <div class="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 pb-4" data-scrollable>
          <Show when={phase() === "loading"}>
            <div class="flex items-center gap-2 py-6" role="status">
              <Loader />
              <span class="text-13-regular text-v2-text-text-muted">{language.t("settings.mcp.editor.loading")}</span>
            </div>
          </Show>

          <Show when={message()}>
            {(text) => (
              <div role="alert" class="flex flex-col gap-1" classList={{ "pb-1": conflict() }}>
                <span class="text-13-regular text-v2-state-fg-danger">{text()}</span>
                <Show when={conflict()}>
                  <span class="text-13-regular text-v2-text-text-muted">
                    {language.t("settings.mcp.editor.conflict")}
                  </span>
                </Show>
              </div>
            )}
          </Show>

          <Show when={draft()}>
            {(current) => (
              <div class="flex flex-col gap-5">
                <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Field class="min-w-0">
                    <Field.Label>{language.t("settings.mcp.editor.field.name")}</Field.Label>
                    <TextInput
                      class="!w-full min-w-0"
                      appearance="base"
                      value={current().name}
                      readOnly={editing()}
                      disabled={saving()}
                      spellcheck={false}
                      autocomplete="off"
                      onInput={(event) => change({ name: event.currentTarget.value })}
                    />
                    <Show when={editing()}>
                      <Field.Prefix>{language.t("settings.mcp.editor.field.name.fixed")}</Field.Prefix>
                    </Show>
                    <Show when={issueOf("name.blank") ?? issueOf("name.invalid")}>
                      {(text) => <Field.Suffix class="!text-v2-state-fg-danger">{text()}</Field.Suffix>}
                    </Show>
                  </Field>

                  <Field class="min-w-0">
                    <Field.Label>{language.t("settings.mcp.editor.field.scope")}</Field.Label>
                    <Select
                      class="!w-full min-w-0"
                      appearance="base"
                      options={[...MCP_SCOPES]}
                      current={current().scope}
                      value={(scope) => scope}
                      label={(scope) => language.t(scopeLabel[scope])}
                      disabled={editing() || saving()}
                      onSelect={(scope) => scope && change({ scope })}
                    />
                  </Field>
                </div>

                <div class="flex flex-col gap-3">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <span class="text-13-medium text-v2-text-text-strong">
                      {language.t("settings.mcp.editor.field.entry")}
                    </span>
                    <div class="inline-flex items-center gap-0.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-0.5">
                      <button
                        type="button"
                        class={modeBtnClass(mode() === "form")}
                        onClick={() => switchMode("form")}
                      >
                        {language.t("settings.mcp.editor.mode.form")}
                      </button>
                      <button
                        type="button"
                        class={modeBtnClass(mode() === "json")}
                        onClick={() => switchMode("json")}
                      >
                        {language.t("settings.mcp.editor.mode.json")}
                      </button>
                    </div>
                  </div>

                  <Show when={modeHint()}>
                    {(hint) => <p class="m-0 text-12-regular text-v2-state-fg-warning">{hint()}</p>}
                  </Show>

                  <Show
                    when={mode() === "form" && parsedEntry()}
                    fallback={
                      <div class="flex flex-col gap-2">
                        <Textarea
                          class="!w-full [&_[data-slot=textarea-v2-textarea]]:font-mono [&_[data-slot=textarea-v2-textarea]]:text-12-regular [&_[data-slot=textarea-v2-textarea]]:leading-5"
                          value={current().json}
                          rows={12}
                          disabled={saving()}
                          spellcheck={false}
                          autocomplete="off"
                          invalid={!!entryIssue()}
                          aria-label={language.t("settings.mcp.editor.field.entry")}
                          onInput={(event) => change({ json: event.currentTarget.value })}
                        />
                        <div class="flex flex-wrap items-baseline justify-between gap-2">
                          <span class="text-11-regular text-v2-text-text-muted">
                            {language.t("settings.mcp.editor.field.entry.hint")}
                          </span>
                          <Show when={entryIssue()}>
                            {(text) => <span class="text-11-regular text-v2-state-fg-danger">{text()}</span>}
                          </Show>
                        </div>
                      </div>
                    }
                  >
                    {(entry) => (
                      <div class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5">
                        <Field>
                          <Field.Label>{language.t("settings.mcp.editor.form.transport")}</Field.Label>
                          <Select
                            class="!w-full min-w-0"
                            appearance="base"
                            options={[...TRANSPORTS]}
                            current={currentTransport()}
                            value={(x) => x}
                            label={(x) => x}
                            disabled={saving()}
                            onSelect={(next) => {
                              if (!next) return
                              mutateEntry((obj) => {
                                obj.type = next
                                if (next === "stdio") {
                                  delete obj.url
                                  delete obj.headers
                                  if (typeof obj.command !== "string") obj.command = ""
                                } else {
                                  delete obj.command
                                  delete obj.args
                                  delete obj.env
                                  if (typeof obj.url !== "string") obj.url = ""
                                }
                                syncFormTextDrafts(obj)
                              })
                            }}
                          />
                        </Field>

                        <Show
                          when={currentTransport() === "stdio"}
                          fallback={
                            <>
                              <Field>
                                <Field.Label>{language.t("settings.mcp.editor.form.url")}</Field.Label>
                                <TextInput
                                  class="!w-full min-w-0"
                                  type="url"
                                  spellcheck={false}
                                  disabled={saving()}
                                  placeholder="https://mcp.example.com/sse"
                                  value={typeof entry().url === "string" ? (entry().url as string) : ""}
                                  onInput={(e) =>
                                    mutateEntry((obj) => {
                                      obj.url = e.currentTarget.value
                                    })
                                  }
                                />
                              </Field>
                              <Field>
                                <Field.Label>{language.t("settings.mcp.editor.form.headers")}</Field.Label>
                                <Textarea
                                  class="font-mono text-12-regular"
                                  rows={3}
                                  spellcheck={false}
                                  disabled={saving()}
                                  placeholder="Authorization: Bearer ..."
                                  value={headersDraft()}
                                  onInput={(e) => {
                                    const raw = e.currentTarget.value
                                    setHeadersDraft(raw)
                                    mutateEntry((obj) => {
                                      const parsed = parseKeyValues(raw, ":")
                                      if (Object.keys(parsed).length > 0) obj.headers = parsed
                                      else delete obj.headers
                                    })
                                  }}
                                />
                              </Field>
                            </>
                          }
                        >
                          <Field>
                            <Field.Label>{language.t("settings.mcp.editor.form.command")}</Field.Label>
                            <TextInput
                              class="!w-full min-w-0"
                              spellcheck={false}
                              disabled={saving()}
                              placeholder="npx"
                              value={typeof entry().command === "string" ? (entry().command as string) : ""}
                              onInput={(e) =>
                                mutateEntry((obj) => {
                                  obj.command = e.currentTarget.value
                                })
                              }
                            />
                          </Field>
                          <Field>
                            <Field.Label>{language.t("settings.mcp.editor.form.args")}</Field.Label>
                            <Textarea
                              class="font-mono text-12-regular"
                              rows={3}
                              spellcheck={false}
                              disabled={saving()}
                              placeholder={"-y\n@modelcontextprotocol/server-example"}
                              value={argsDraft()}
                              onInput={(e) => {
                                const raw = e.currentTarget.value
                                setArgsDraft(raw)
                                mutateEntry((obj) => {
                                  const args = raw
                                    .split("\n")
                                    .map((line) => line.trim())
                                    .filter(Boolean)
                                  if (args.length > 0) obj.args = args
                                  else delete obj.args
                                })
                              }}
                            />
                          </Field>
                          <Field>
                            <Field.Label>{language.t("settings.mcp.editor.form.env")}</Field.Label>
                            <Textarea
                              class="font-mono text-12-regular"
                              rows={3}
                              spellcheck={false}
                              disabled={saving()}
                              placeholder="API_KEY=..."
                              value={envDraft()}
                              onInput={(e) => {
                                const raw = e.currentTarget.value
                                setEnvDraft(raw)
                                mutateEntry((obj) => {
                                  const env = parseKeyValues(raw, "=")
                                  if (Object.keys(env).length > 0) obj.env = env
                                  else delete obj.env
                                })
                              }}
                            />
                          </Field>
                        </Show>

                        <Show when={entryIssue()}>
                          {(text) => <span class="text-11-regular text-v2-state-fg-danger">{text()}</span>}
                        </Show>
                      </div>
                    )}
                  </Show>
                </div>

                <div class="flex flex-col gap-2">
                  <div class="flex items-baseline gap-2">
                    <span class="text-13-regular font-medium text-v2-text-text-base">
                      {language.t("settings.mcp.editor.tools.title")}
                    </span>
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.mcp.editor.tools.count", { count: tools().length })}
                    </span>
                  </div>
                  <Show
                    when={tools().length > 0}
                    fallback={
                      <span class="text-11-regular text-v2-text-text-muted">
                        {language.t(
                          editing()
                            ? "settings.mcp.editor.tools.unavailable"
                            : "settings.mcp.editor.tools.afterSave",
                        )}
                      </span>
                    }
                  >
                    <div class="flex max-h-64 flex-col gap-2 overflow-y-auto pr-1" data-scrollable>
                      <For each={tools()}>
                        {(tool) => (
                          <div class="flex items-start gap-2">
                            <Switch
                              checked={!disabledToolsOf(draft()?.json ?? "").includes(tool.name)}
                              disabled={saving()}
                              hideLabel
                              onChange={(enabled) =>
                                change({ json: withToolEnabled(draft()?.json ?? "", tool.name, enabled) })
                              }
                            >
                              {tool.name}
                            </Switch>
                            <button
                              type="button"
                              class="flex min-w-0 flex-1 flex-col items-start gap-0.5 text-left"
                              aria-label={language.t("settings.mcp.editor.tool.open", { name: tool.name })}
                              onClick={() => void dialog.push(() => <DialogMcpTool server={serverName()} tool={tool} />)}
                            >
                              <span class="w-full truncate text-12-medium text-v2-text-text-base">{tool.name}</span>
                              <Show when={tool.description}>
                                {(description) => (
                                  <span class="w-full truncate text-11-regular text-v2-text-text-muted">
                                    {description()}
                                  </span>
                                )}
                              </Show>
                            </button>
                          </div>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              </div>
            )}
          </Show>
        </div>
      </DialogBody>

      <DialogFooter>
        <Button variant="ghost" disabled={!canClose()} onClick={() => dispatch({ type: "close.requested" })}>
          {language.t("common.cancel")}
        </Button>

        <Show when={conflict() || (phase() === "failed" && !draft())}>
          <Button variant="contrast" onClick={() => dispatch({ type: "retry.requested" })}>
            {language.t(conflict() ? "settings.mcp.editor.reopen" : "common.retry")}
          </Button>
        </Show>

        <Show when={!!draft() && !conflict()}>
          <Button variant="submit" disabled={!canSave()} onClick={() => dispatch({ type: "save.requested" })}>
            {language.t(saving() ? "settings.mcp.editor.saving" : "common.save")}
          </Button>
        </Show>
      </DialogFooter>
    </Dialog>
  )
}
