import { For, Show, createSignal, onCleanup, onMount, untrack } from "solid-js"
import type { SetStoreFunction } from "solid-js/store"
import type { ProviderAcpDetectedAgent, ProviderAcpModeOption } from "@opencode/client/heyapi"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { Select } from "@opencode/ui/select"
import { TextInput } from "@opencode/ui/text-input"
import { Textarea } from "@opencode/ui/textarea"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import type { AcpDraft } from "./presets"

const PERMISSION_OPTIONS = ["", "ask", "allow", "deny"] as const
const PROCESS_OPTIONS = ["", "shared", "per_session"] as const

export function AcpFields(props: {
  draft: AcpDraft
  set: SetStoreFunction<AcpDraft>
  discoveredModes?: ProviderAcpModeOption[]
  discoveredAuthMethods?: string[]
  onMutate?: () => void
}) {
  const language = useLanguage()
  const serverSDK = useServerSDK()
  const [detected, setDetected] = createSignal<ProviderAcpDetectedAgent[]>([])
  const [more, setMore] = createSignal(
    untrack(() =>
      Boolean(
        props.draft.cwd ||
          props.draft.authMethod ||
          props.draft.idleTimeoutMS ||
          props.draft.env ||
          props.draft.modeAgent ||
          props.draft.modePlan ||
          props.draft.modeAsk ||
          !props.draft.clientFSRead ||
          props.draft.clientFSWrite ||
          props.draft.clientTerminal,
      ),
    ),
  )

  onMount(() => {
    const abort = new AbortController()
    onCleanup(() => abort.abort())
    void serverSDK.api.provider.acp
      .detect(undefined, { signal: abort.signal })
      .then((res) => {
        if (!abort.signal.aborted) setDetected(res?.agents ?? [])
      })
      .catch(() => {})
  })

  const applyDetected = (agent: ProviderAcpDetectedAgent) => {
    props.onMutate?.()
    props.set("command", agent.command)
    props.set("args", (agent.args ?? []).join("\n"))
    if (agent.authMethod) props.set("authMethod", agent.authMethod)
    if (agent.planMode) props.set("modePlan", agent.planMode)
  }

  const update = <K extends keyof AcpDraft>(key: K, value: AcpDraft[K]) => {
    if (props.draft[key] !== value) props.onMutate?.()
    props.set(key, value)
  }

  const commandMissing = () => !props.draft.command.trim()

  const permissionLabel = (value: string) => {
    switch (value) {
      case "allow":
        return language.t("settings.providers.acp.permissions.allow")
      case "deny":
        return language.t("settings.providers.acp.permissions.deny")
      case "ask":
        return language.t("settings.providers.acp.permissions.ask")
      default:
        return language.t("settings.providers.acp.permissions.default")
    }
  }

  const processLabel = (value: string) => {
    switch (value) {
      case "per_session":
        return language.t("settings.providers.acp.process.perSession")
      case "shared":
        return language.t("settings.providers.acp.process.shared")
      default:
        return language.t("settings.providers.acp.process.default")
    }
  }

  return (
    <div
      class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5"
      data-testid="acp-fields"
    >
      <div class="flex flex-col gap-0.5">
        <div class="text-13-medium text-v2-text-text-strong">{language.t("settings.providers.acp.title")}</div>
        <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.providers.acp.description")}</p>
      </div>

      <Show when={detected().length > 0}>
        <div class="flex flex-col gap-1.5" data-testid="acp-detected-agents">
          <span class="text-11-medium text-v2-text-text-muted">
            {language.t("settings.providers.acp.detectedAgents")}
          </span>
          <div class="flex flex-wrap gap-1.5">
            <For each={detected()}>
              {(agent) => (
                <button
                  type="button"
                  class="inline-flex max-w-full flex-wrap items-center gap-1.5 rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 py-1 text-left text-11-medium text-v2-text-text-base hover:border-v2-border-border-strong hover:text-v2-text-text-strong"
                  title={`${agent.resolvedPath}${agent.description ? ` — ${agent.description}` : ""}`}
                  onClick={() => applyDetected(agent)}
                >
                  <span>{agent.name}</span>
                  <code class="break-all font-mono text-11-regular text-v2-text-text-muted">
                    {[agent.command, ...(agent.args ?? [])].join(" ")}
                  </code>
                </button>
              )}
            </For>
          </div>
        </div>
      </Show>

      <Field>
        <Field.Label tooltip={language.t("settings.providers.acp.commandHint")}>
          {language.t("settings.providers.acp.command")}
        </Field.Label>
        <TextInput
          class="!w-full min-w-0 font-mono text-12-regular"
          invalid={commandMissing()}
          placeholder="claude-agent-acp"
          autocomplete="off"
          spellcheck={false}
          value={props.draft.command}
          onInput={(e) => update("command", e.currentTarget.value)}
        />
      </Field>
      <Show when={commandMissing()}>
        <p class="m-0 text-12-regular text-v2-state-fg-warning">
          {language.t("settings.providers.acp.commandRequired")}
        </p>
      </Show>

      <Field>
        <Field.Label tooltip={language.t("settings.providers.acp.argsHint")}>
          {language.t("settings.providers.acp.args")}
        </Field.Label>
        <Textarea
          class="font-mono text-12-regular"
          rows={2}
          autocomplete="off"
          spellcheck={false}
          placeholder="acp"
          value={props.draft.args}
          onInput={(e) => update("args", e.currentTarget.value)}
        />
      </Field>

      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field class="min-w-0">
          <Field.Label tooltip={language.t("settings.providers.acp.permissionsHint")}>
            {language.t("settings.providers.acp.permissions")}
          </Field.Label>
          <Select
            class="!w-full min-w-0"
            appearance="base"
            options={[...PERMISSION_OPTIONS]}
            current={props.draft.permissions}
            value={(v) => v}
            label={permissionLabel}
            onSelect={(v) => {
              if (v !== undefined && v !== null) update("permissions", v)
            }}
          />
        </Field>

        <Field class="min-w-0">
          <Field.Label tooltip={language.t("settings.providers.acp.processHint")}>
            {language.t("settings.providers.acp.process")}
          </Field.Label>
          <Select
            class="!w-full min-w-0"
            appearance="base"
            options={[...PROCESS_OPTIONS]}
            current={props.draft.process}
            value={(v) => v}
            label={processLabel}
            onSelect={(v) => {
              if (v !== undefined && v !== null) update("process", v)
            }}
          />
        </Field>
      </div>

      <button
        type="button"
        class="flex w-fit items-center gap-1.5 text-12-medium text-v2-text-text-muted hover:text-v2-text-text-base"
        aria-expanded={more()}
        onClick={() => setMore((v) => !v)}
      >
        <Icon name={more() ? "chevron-down" : "chevron-right"} size="small" />
        <span>{language.t("settings.providers.acp.moreOptions")}</span>
      </button>

      <Show when={more()}>
        <div class="flex flex-col gap-3 border-t-[0.5px] border-v2-border-border-muted pt-3">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.acp.cwdHint")}>
                {language.t("settings.providers.acp.cwd")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0 font-mono text-12-regular"
                placeholder="${CWD}"
                autocomplete="off"
                spellcheck={false}
                value={props.draft.cwd}
                onInput={(e) => update("cwd", e.currentTarget.value)}
              />
            </Field>

            <Field class="min-w-0">
              <Field.Label tooltip={language.t("settings.providers.acp.authMethodHint")}>
                {language.t("settings.providers.acp.authMethod")}
              </Field.Label>
              <TextInput
                class="!w-full min-w-0 font-mono text-12-regular"
                placeholder="api-key"
                autocomplete="off"
                spellcheck={false}
                value={props.draft.authMethod}
                onInput={(e) => update("authMethod", e.currentTarget.value)}
              />
              <Show when={(props.discoveredAuthMethods?.length ?? 0) > 0}>
                <div class="mt-1 flex flex-wrap gap-1">
                  <For each={props.discoveredAuthMethods}>
                    {(method) => (
                      <button
                        type="button"
                        class="rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-1.5 py-0.5 font-mono text-11-regular text-v2-text-text-muted hover:text-v2-text-text-strong"
                        onClick={() => update("authMethod", method)}
                      >
                        {method}
                      </button>
                    )}
                  </For>
                </div>
              </Show>
            </Field>
          </div>

          <Field>
            <Field.Label tooltip={language.t("settings.providers.acp.idleTimeoutHint")}>
              {language.t("settings.providers.acp.idleTimeout")}
            </Field.Label>
            <TextInput
              class="!w-full min-w-0"
              type="number"
              numeric
              min="0"
              placeholder="0"
              value={props.draft.idleTimeoutMS}
              onInput={(e) => update("idleTimeoutMS", e.currentTarget.value)}
            />
          </Field>

          <Field>
            <Field.Label tooltip={language.t("settings.providers.acp.envHint")}>
              {language.t("settings.providers.acp.env")}
            </Field.Label>
            <Textarea
              class="font-mono text-12-regular"
              rows={2}
              autocomplete="off"
              spellcheck={false}
              placeholder="OPENAI_API_KEY=sk-..."
              value={props.draft.env}
              onInput={(e) => update("env", e.currentTarget.value)}
            />
          </Field>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Field class="min-w-0">
              <Field.Label>{language.t("settings.providers.acp.modeAgent")}</Field.Label>
              <TextInput
                class="!w-full min-w-0 font-mono text-12-regular"
                autocomplete="off"
                spellcheck={false}
                value={props.draft.modeAgent}
                onInput={(e) => update("modeAgent", e.currentTarget.value)}
              />
            </Field>
            <Field class="min-w-0">
              <Field.Label>{language.t("settings.providers.acp.modePlan")}</Field.Label>
              <TextInput
                class="!w-full min-w-0 font-mono text-12-regular"
                autocomplete="off"
                spellcheck={false}
                value={props.draft.modePlan}
                onInput={(e) => update("modePlan", e.currentTarget.value)}
              />
            </Field>
            <Field class="min-w-0">
              <Field.Label>{language.t("settings.providers.acp.modeAsk")}</Field.Label>
              <TextInput
                class="!w-full min-w-0 font-mono text-12-regular"
                autocomplete="off"
                spellcheck={false}
                value={props.draft.modeAsk}
                onInput={(e) => update("modeAsk", e.currentTarget.value)}
              />
            </Field>
          </div>

          <Show when={(props.discoveredModes?.length ?? 0) > 0}>
            <div class="flex flex-col gap-1.5" data-testid="acp-discovered-modes">
              <span class="text-11-medium text-v2-text-text-muted">
                {language.t("settings.providers.acp.discoveredModes")}
              </span>
              <div class="flex flex-wrap gap-1.5">
                <For each={props.discoveredModes}>
                  {(m) => (
                    <span
                      class="inline-flex max-w-full flex-wrap items-center gap-1 rounded border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-base px-2 py-0.5 text-11-regular text-v2-text-text-muted"
                      title={m.description || m.name || m.id}
                    >
                      <code class="font-mono text-v2-text-text-strong">{m.id}</code>
                      <button
                        type="button"
                        class="underline-offset-2 hover:text-v2-text-text-strong hover:underline"
                        onClick={() => update("modeAgent", m.id)}
                      >
                        Agent
                      </button>
                      <span>·</span>
                      <button
                        type="button"
                        class="underline-offset-2 hover:text-v2-text-text-strong hover:underline"
                        onClick={() => update("modePlan", m.id)}
                      >
                        Plan
                      </button>
                      <span>·</span>
                      <button
                        type="button"
                        class="underline-offset-2 hover:text-v2-text-text-strong hover:underline"
                        onClick={() => update("modeAsk", m.id)}
                      >
                        Ask
                      </button>
                    </span>
                  )}
                </For>
              </div>
            </div>
          </Show>

          <div class="flex flex-col gap-1.5 border-t-[0.5px] border-v2-border-border-muted pt-3">
            <span class="text-12-medium text-v2-text-text-strong">
              {language.t("settings.providers.acp.clientCapabilities")}
            </span>
            <p class="m-0 text-11-regular text-v2-text-text-muted">
              {language.t("settings.providers.acp.clientCapabilitiesHint")}
            </p>
            <label class="flex items-center gap-2 text-12-regular text-v2-text-text-base">
              <input
                type="checkbox"
                checked={props.draft.clientFSRead}
                onChange={(e) => update("clientFSRead", e.currentTarget.checked)}
              />
              <span>{language.t("settings.providers.acp.clientFSRead")}</span>
            </label>
            <label class="flex items-center gap-2 text-12-regular text-v2-text-text-base">
              <input
                type="checkbox"
                checked={props.draft.clientFSWrite}
                onChange={(e) => update("clientFSWrite", e.currentTarget.checked)}
              />
              <span>{language.t("settings.providers.acp.clientFSWrite")}</span>
            </label>
            <label class="flex items-center gap-2 text-12-regular text-v2-text-text-base">
              <input
                type="checkbox"
                checked={props.draft.clientTerminal}
                onChange={(e) => update("clientTerminal", e.currentTarget.checked)}
              />
              <span>{language.t("settings.providers.acp.clientTerminal")}</span>
            </label>
          </div>
        </div>
      </Show>
    </div>
  )
}
