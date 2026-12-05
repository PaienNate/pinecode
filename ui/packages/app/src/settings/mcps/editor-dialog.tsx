import { Button } from "@opencode/ui/button"
import { Checkbox } from "@opencode/ui/checkbox"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { Textarea } from "@opencode/ui/textarea"
import { useDialog } from "@opencode/ui/context/dialog"
import { type Component, For, Index, onCleanup, onMount, Show, createSignal, untrack } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import {
  MCP_SCOPES,
  MCP_TRANSPORTS,
  type McpEditorDraft,
  type McpEditorIssue,
  type McpEditorRow,
  type McpEditorTarget,
  type McpTransport,
} from "./editor"
import {
  INITIAL_MCP_EDITOR_STATE,
  selectMcpEditorCanClose,
  selectMcpEditorCanSave,
  selectMcpEditorConflict,
  selectMcpEditorDraft,
  selectMcpEditorIssues,
  selectMcpEditorMessage,
  selectMcpEditorPhase,
  selectMcpEditorSaving,
  selectMcpEditorTools,
  transitionMcpEditor,
  type McpEditorEffect,
  type McpEditorEvent,
  type McpEditorState,
} from "./editor-machine"

const transportLabel = {
  stdio: "settings.mcp.editor.transport.stdio",
  http: "settings.mcp.editor.transport.http",
  sse: "settings.mcp.editor.transport.sse",
} as const

const scopeLabel = {
  project: "settings.mcp.editor.scope.project",
  global: "settings.mcp.editor.scope.global",
} as const

const issueLabel = {
  "name.blank": "settings.mcp.editor.error.name.blank",
  "name.invalid": "settings.mcp.editor.error.name.invalid",
  "command.required": "settings.mcp.editor.error.command.required",
  "url.required": "settings.mcp.editor.error.url.required",
  "args.blank": "settings.mcp.editor.error.args.blank",
} as const

/**
 * The server refuses a write whose basis is no longer on disk with 409, which is the one failure the
 * editor cannot fix by saving again: the declaration has to be read back first.
 */
function isConflict(cause: unknown) {
  return typeof cause === "object" && cause !== null && (cause as { status?: unknown }).status === 409
}

/**
 * Add or edit one MCP server declaration. The dialog owns no list: it writes the declaration and
 * reports through `onSaved`, so whoever opened it can read the list again.
 */
export const DialogMcpEditor: Component<{
  target: McpEditorTarget
  /** The directory the declaration belongs to; a project declaration is written in its config. */
  directory: string
  onSaved?: (target: McpEditorTarget) => void
}> = (props) => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const dialog = useDialog()

  const [state, setState] = createSignal<McpEditorState>(INITIAL_MCP_EDITOR_STATE)
  const runs = new Map<number, AbortController>()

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
    // An aborted request answers with an error too, and the machine must not hear about it.
    const lost = () => controller.signal.aborted
    const failure = (cause: unknown) => formatServerError(cause, language.t)

    if (effect.type === "load") {
      void serverSdk.api.mcp.server
        .get({ server: effect.server, location }, { signal: controller.signal })
        .then(
          (response) => {
            if (lost()) return
            dispatch({ type: "load.succeeded", attempt, detail: response.data })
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

  onMount(() => dispatch({ type: "opened", target: props.target }))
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

  /** The draft after one edit, sent back through the machine so the phase decides what it means. */
  const change = (patch: Partial<McpEditorDraft>) => {
    const current = draft()

    if (!current) return
    dispatch({ type: "draft.changed", draft: { ...current, ...patch } })
  }

  const issueOf = (issue: McpEditorIssue) => (issues().includes(issue) ? language.t(issueLabel[issue]) : undefined)

  return (
    <Dialog size="large" preventBackdropDismiss={!canClose()}>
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
                <Field>
                  <Field.Label>{language.t("settings.mcp.editor.field.name")}</Field.Label>
                  <TextInput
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

                <div class="flex flex-col gap-2">
                  <span class="text-13-regular font-medium text-v2-text-text-base">
                    {language.t("settings.mcp.editor.field.scope")}
                  </span>
                  <Select
                    appearance="base"
                    options={[...MCP_SCOPES]}
                    current={current().scope}
                    value={(scope) => scope}
                    label={(scope) => language.t(scopeLabel[scope])}
                    disabled={editing() || saving()}
                    onSelect={(scope) => scope && change({ scope })}
                  />
                </div>

                <div class="flex flex-col gap-2">
                  <span class="text-13-regular font-medium text-v2-text-text-base">
                    {language.t("settings.mcp.editor.field.transport")}
                  </span>
                  <Select
                    appearance="base"
                    options={[...MCP_TRANSPORTS]}
                    current={current().transport}
                    value={(transport) => transport}
                    label={(transport) => language.t(transportLabel[transport])}
                    disabled={saving()}
                    onSelect={(transport: McpTransport | null) => transport && change({ transport })}
                  />
                </div>

                {/* Both variants keep their own fields in the draft, so switching transport never
                    clears what the reader typed for the other one. */}
                <Show when={current().transport === "stdio"}>
                  <Field>
                    <Field.Label>{language.t("settings.mcp.editor.field.command")}</Field.Label>
                    <TextInput
                      appearance="base"
                      value={current().command}
                      disabled={saving()}
                      placeholder={language.t("settings.mcp.editor.field.command.placeholder")}
                      spellcheck={false}
                      autocomplete="off"
                      invalid={!!issueOf("command.required")}
                      onInput={(event) => change({ command: event.currentTarget.value })}
                    />
                    <Show when={issueOf("command.required")}>
                      {(text) => <Field.Suffix class="!text-v2-state-fg-danger">{text()}</Field.Suffix>}
                    </Show>
                  </Field>

                  <Field>
                    <Field.Label>{language.t("settings.mcp.editor.field.args")}</Field.Label>
                    <Textarea
                      value={current().args.join("\n")}
                      rows={3}
                      disabled={saving()}
                      spellcheck={false}
                      invalid={!!issueOf("args.blank")}
                      onInput={(event) => change({ args: event.currentTarget.value.split("\n") })}
                    />
                    <Field.Prefix>{language.t("settings.mcp.editor.field.args.hint")}</Field.Prefix>
                    <Show when={issueOf("args.blank")}>
                      {(text) => <Field.Suffix class="!text-v2-state-fg-danger">{text()}</Field.Suffix>}
                    </Show>
                  </Field>

                  <Rows
                    label={language.t("settings.mcp.editor.field.environment")}
                    rows={current().environment}
                    disabled={saving()}
                    onRows={(environment) => change({ environment })}
                  />
                </Show>

                <Show when={current().transport !== "stdio"}>
                  <Field>
                    <Field.Label>{language.t("settings.mcp.editor.field.url")}</Field.Label>
                    <TextInput
                      appearance="base"
                      value={current().url}
                      disabled={saving()}
                      placeholder={language.t("settings.mcp.editor.field.url.placeholder")}
                      spellcheck={false}
                      autocomplete="off"
                      invalid={!!issueOf("url.required")}
                      onInput={(event) => change({ url: event.currentTarget.value })}
                    />
                    <Show when={issueOf("url.required")}>
                      {(text) => <Field.Suffix class="!text-v2-state-fg-danger">{text()}</Field.Suffix>}
                    </Show>
                  </Field>

                  <Rows
                    label={language.t("settings.mcp.editor.field.headers")}
                    rows={current().headers}
                    disabled={saving()}
                    onRows={(headers) => change({ headers })}
                  />
                </Show>

                <div class="flex flex-col gap-1">
                  <Switch
                    checked={current().disabled}
                    disabled={saving()}
                    onChange={(disabled) => change({ disabled })}
                  >
                    {language.t("settings.mcp.editor.field.disabled")}
                  </Switch>
                  <span class="text-13-regular text-v2-text-text-muted">
                    {language.t("settings.mcp.editor.field.disabled.hint")}
                  </span>
                </div>

                <div class="flex flex-col gap-1">
                  <span class="text-13-regular font-medium text-v2-text-text-base">
                    {language.t("settings.mcp.editor.field.tools")}
                  </span>
                  <span class="text-13-regular text-v2-text-text-muted">
                    {language.t("settings.mcp.editor.field.tools.hint")}
                  </span>
                  <Show
                    when={tools().length > 0}
                    fallback={
                      <span class="text-13-regular text-v2-text-text-faint">
                        {language.t("settings.mcp.editor.field.tools.empty")}
                      </span>
                    }
                  >
                    <div class="flex flex-col gap-2 pt-1">
                      <For each={tools()}>
                        {(tool) => (
                          <Checkbox
                            appearance="compact"
                            checked={current().disabledTools.includes(tool.name)}
                            disabled={saving()}
                            description={tool.description}
                            onChange={(disabled) =>
                              change({
                                disabledTools: disabled
                                  ? [...current().disabledTools, tool.name]
                                  : current().disabledTools.filter((name) => name !== tool.name),
                              })
                            }
                          >
                            {tool.name}
                          </Checkbox>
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

        {/* A stale basis cannot be saved over, so the only way forward is to read it again. */}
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

/**
 * The environment variables or headers of a declaration, one key/value pair per row. An untouched
 * row whose value the server stores shows a placeholder rather than the value: the draft keeps the
 * redaction marker and hands it straight back, so nothing here can reveal a secret.
 */
const Rows: Component<{
  label: string
  rows: readonly McpEditorRow[]
  disabled: boolean
  onRows: (rows: readonly McpEditorRow[]) => void
}> = (props) => {
  const language = useLanguage()

  // Indexed rather than keyed by row identity: editing a row must update its inputs in place, or the
  // field the reader is typing in is replaced on every keystroke and loses focus.
  return (
    <div class="flex flex-col gap-2">
      <span class="text-13-regular font-medium text-v2-text-text-base">{props.label}</span>
      <Index each={props.rows}>
        {(row, index) => {
          // One read: `row()` answered twice would not narrow, and a stored value has no text to show.
          const value = () => row().value
          const text = () => {
            const current = value()

            return current.kind === "typed" ? current.text : ""
          }

          return (
            <div class="flex items-start gap-2">
              <TextInput
                class="flex-1"
                appearance="base"
                value={row().key}
                disabled={props.disabled}
                placeholder={language.t("settings.mcp.editor.row.key")}
                aria-label={language.t("settings.mcp.editor.row.key")}
                spellcheck={false}
                autocomplete="off"
                onInput={(event) =>
                  props.onRows(
                    props.rows.map((current, at) =>
                      at === index ? { ...current, key: event.currentTarget.value } : current,
                    ),
                  )
                }
              />
              <TextInput
                class="flex-1"
                appearance="base"
                value={text()}
                disabled={props.disabled}
                placeholder={
                  value().kind === "kept"
                    ? language.t("settings.mcp.editor.secret.stored")
                    : language.t("settings.mcp.editor.row.value")
                }
                aria-label={language.t("settings.mcp.editor.row.value")}
                spellcheck={false}
                autocomplete="off"
                onInput={(event) =>
                  props.onRows(
                    props.rows.map((current, at) =>
                      at === index ? { ...current, value: { kind: "typed", text: event.currentTarget.value } } : current,
                    ),
                  )
                }
              />
              <IconButton
                type="button"
                size="small"
                variant="ghost-muted"
                aria-label={language.t("settings.mcp.editor.row.remove")}
                disabled={props.disabled}
                icon={<Icon name="trash" />}
                onClick={() => props.onRows(props.rows.filter((_, at) => at !== index))}
              />
            </div>
          )
        }}
      </Index>
      <Show when={props.rows.some((row) => row.value.kind === "kept")}>
        <span class="text-13-regular text-v2-text-text-muted">{language.t("settings.mcp.editor.secret.hint")}</span>
      </Show>
      <div>
        <Button
          size="small"
          variant="ghost-muted"
          icon="plus"
          disabled={props.disabled}
          onClick={() => props.onRows([...props.rows, { key: "", value: { kind: "typed", text: "" } }])}
        >
          {language.t("settings.mcp.editor.row.add")}
        </Button>
      </div>
    </div>
  )
}
