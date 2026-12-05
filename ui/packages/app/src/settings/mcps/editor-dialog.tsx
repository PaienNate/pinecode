import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { Textarea } from "@opencode/ui/textarea"
import { useDialog } from "@opencode/ui/context/dialog"
import { type Component, For, onCleanup, onMount, Show, createSignal, untrack } from "solid-js"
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

  // The entry has one field, so its three possible complaints share one line under it.
  const serverName = () => (props.target.kind === "edit" ? props.target.name : "")

  const entryIssue = () =>
    issueOf("json.invalid") ?? issueOf("json.object") ?? issueOf("transport.required")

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
                    {language.t("settings.mcp.editor.field.entry")}
                  </span>
                  {/* The code font and the full width are what make an entry readable: the
                      component's own width is its `cols`, which is a third of the dialog. */}
                  <Textarea
                    class="!w-full [&_[data-slot=textarea-v2-textarea]]:font-mono [&_[data-slot=textarea-v2-textarea]]:text-12-regular [&_[data-slot=textarea-v2-textarea]]:leading-5"
                    value={current().json}
                    rows={18}
                    disabled={saving()}
                    spellcheck={false}
                    autocomplete="off"
                    invalid={!!entryIssue()}
                    aria-label={language.t("settings.mcp.editor.field.entry")}
                    onInput={(event) => change({ json: event.currentTarget.value })}
                  />
                  <div class="flex items-baseline justify-between gap-3">
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.mcp.editor.field.entry.hint")}
                    </span>
                    <Show when={entryIssue()}>
                      {(text) => <span class="text-11-regular text-v2-state-fg-danger">{text()}</span>}
                    </Show>
                  </div>
                </div>

                {/* What this server offers, as it last reported. The switches edit the
                    "disabledTools" of the entry above, so the text stays the one source of truth
                    and a reader can still write the list by hand. */}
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
                            {/* The row carries the title and one line of the description; a real
                                server's descriptions run to hundreds of words, so the rest lives
                                behind the click, as a skill's body does. */}
                            <button
                              type="button"
                              class="flex min-w-0 flex-1 flex-col items-start gap-0.5 text-left"
                              aria-label={language.t("settings.mcp.editor.tool.open", { name: tool.name })}
                              // push, not show: the editor stays underneath, so closing the preview
                              // returns to the switches instead of losing them.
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
