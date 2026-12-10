import type {
  ProviderAcpConfigOption,
  ProviderAcpModeOption,
  ProviderAcpRuntimeStatus,
} from "@opencode/client/promise"
import { Select } from "@opencode/ui/select"
import { Tooltip } from "@opencode/ui/tooltip"
import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import type { ModelSelection } from "@/providers/models/selection"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { useWorkspaceLocation } from "@/workspaces/location"

type ModeChoice = { id: string; label: string; description?: string }

/**
 * Compact session-level ACP mode & dynamic configOption switchers rendered
 * next to the model chip in the composer ONLY when the selected model belongs
 * to an ACP provider that advertises session modes or extra configOptions.
 * Non-ACP providers and minimal ACP agents render nothing at all.
 */
export function ComposerACPModeControl(props: {
  sessionID?: string
  selection: ModelSelection
  disabled?: boolean
}) {
  const language = useLanguage()
  const serverSDK = useServerSDK()
  const data = useData()
  const location = useWorkspaceLocation()

  const [statuses, setStatuses] = createSignal<ProviderAcpRuntimeStatus[]>([])
  const [saving, setSaving] = createSignal(false)

  const selectedProviderID = createMemo(() => props.selection.current()?.provider.id ?? props.selection.key()?.providerID)
  const sessionInfo = createMemo(() => (props.sessionID ? data.session.get(props.sessionID) : undefined))
  const storedMode = createMemo(() => {
    const meta = sessionInfo()?.metadata as Record<string, unknown> | undefined
    const raw = meta?.acpMode
    return typeof raw === "string" ? raw.trim() : ""
  })
  const storedConfig = createMemo<Record<string, unknown>>(() => {
    const meta = sessionInfo()?.metadata as Record<string, unknown> | undefined
    const raw = meta?.acpConfig
    return raw && typeof raw === "object" && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {}
  })

  createEffect(() => {
    const providerID = selectedProviderID()
    const dir = location()?.directory
    // Re-read when provider, directory, or session metadata changes so newly
    // discovered ACP modes/configOptions appear right after the first prompt.
    void storedMode()
    void storedConfig()
    if (!providerID) return

    const abort = new AbortController()
    onCleanup(() => abort.abort())

    void serverSDK.api.provider.acp
      .status({ directory: dir }, { signal: abort.signal })
      .then((res) => {
        if (!abort.signal.aborted) setStatuses(res?.data ?? [])
      })
      .catch(() => {
        // Ignore transient network errors or servers without ACP status.
      })
  })

  const activeStatus = createMemo(() => {
    const pid = selectedProviderID()
    if (!pid) return undefined
    return statuses().find((s) => s.providerID === pid)
  })

  const choices = createMemo<ModeChoice[]>(() => {
    const modes: ProviderAcpModeOption[] = activeStatus()?.modes ?? []
    if (modes.length === 0) return []
    return modes.map((m) => ({
      id: m.id,
      label: m.name?.trim() || m.id,
      description: m.description?.trim() || undefined,
    }))
  })

  const configOptions = createMemo<ProviderAcpConfigOption[]>(() => activeStatus()?.configOptions ?? [])

  const currentChoice = createMemo<ModeChoice | undefined>(() => {
    const list = choices()
    if (list.length === 0) return undefined
    const wanted = storedMode() || activeStatus()?.currentMode || ""
    return list.find((c) => c.id === wanted) ?? list[0]
  })

  const tooltipText = createMemo(() => {
    const st = activeStatus()
    const base = language.t("composer.acpMode.tooltip")
    if (!st) return base
    const details = [st.agentName, st.tier].filter(Boolean).join(" · ")
    return details ? `${base} (${details})` : base
  })

  const selectMode = async (option: ModeChoice | undefined) => {
    const sid = props.sessionID
    if (!option || !sid || saving()) return
    if (option.id === currentChoice()?.id && storedMode() === option.id) return
    setSaving(true)
    try {
      await serverSDK.api.session.acp.mode.set({ sessionID: sid, mode: option.id })
      showToast({
        variant: "success",
        title: language.t("composer.acpMode.changed", { mode: option.label }),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setSaving(false)
    }
  }

  const selectConfigOption = async (opt: ProviderAcpConfigOption, value: string) => {
    const sid = props.sessionID
    if (!sid || saving()) return
    setSaving(true)
    try {
      await serverSDK.api.session.acp.config.set({
        sessionID: sid,
        configID: opt.id,
        value,
      })
      const label = opt.options?.find((c) => c.value === value)?.name || value
      showToast({
        variant: "success",
        title: language.t("composer.acpConfig.changed", { name: opt.name || opt.id, value: label }),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setSaving(false)
    }
  }

  const toggleConfigBool = async (opt: ProviderAcpConfigOption, next: boolean) => {
    const sid = props.sessionID
    if (!sid || saving()) return
    setSaving(true)
    try {
      await serverSDK.api.session.acp.config.set({
        sessionID: sid,
        configID: opt.id,
        boolValue: next,
      })
      showToast({
        variant: "success",
        title: language.t("composer.acpConfig.changed", {
          name: opt.name || opt.id,
          value: next ? language.t("composer.acpConfig.on") : language.t("composer.acpConfig.off"),
        }),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <Show when={props.sessionID && (choices().length > 0 || configOptions().length > 0)}>
      <div class="flex min-w-0 max-w-full flex-wrap items-center gap-1">
        <Show when={choices().length > 0}>
          <Tooltip placement="top" value={tooltipText()}>
            <div class="shrink-0" data-action="composer-acp-mode">
              <Select
                options={choices()}
                current={currentChoice()}
                value={(opt) => opt.id}
                label={(opt) => opt.label}
                appearance="inline"
                placement="top-start"
                gutter={6}
                disabled={props.disabled || saving()}
                onSelect={(opt) => void selectMode(opt ?? undefined)}
              />
            </div>
          </Tooltip>
        </Show>

        <For each={configOptions()}>
          {(opt) => {
            if (opt.type === "boolean") {
              const current = () => {
                const stored = storedConfig()[opt.id]
                if (typeof stored === "boolean") return stored
                return Boolean(opt.currentBool)
              }
              return (
                <Tooltip placement="top" value={opt.description || opt.name || opt.id}>
                  <button
                    type="button"
                    data-action={`composer-acp-config-${opt.id}`}
                    disabled={props.disabled || saving()}
                    class="inline-flex h-6 items-center gap-1 rounded px-2 text-12-medium transition-colors"
                    classList={{
                      "bg-v2-background-bg-layer-02 text-v2-text-text-strong": current(),
                      "text-v2-text-text-muted hover:text-v2-text-text-base": !current(),
                    }}
                    onClick={() => void toggleConfigBool(opt, !current())}
                  >
                    <span>{opt.name || opt.id}</span>
                    <span class="text-11-regular opacity-75">
                      {current() ? language.t("composer.acpConfig.on") : language.t("composer.acpConfig.off")}
                    </span>
                  </button>
                </Tooltip>
              )
            }
            const selectChoices = () =>
              (opt.options ?? []).map((c) => ({
                id: c.value,
                label: c.name?.trim() || c.value,
                description: c.description?.trim() || undefined,
              }))
            const currentOpt = () => {
              const list = selectChoices()
              if (list.length === 0) return undefined
              const stored = storedConfig()[opt.id]
              const wanted = typeof stored === "string" && stored.trim() ? stored.trim() : opt.currentValue || ""
              return list.find((c) => c.id === wanted) ?? list[0]
            }
            return (
              <Show when={selectChoices().length > 0}>
                <Tooltip placement="top" value={opt.description || opt.name || opt.id}>
                  <div class="shrink-0" data-action={`composer-acp-config-${opt.id}`}>
                    <Select
                      options={selectChoices()}
                      current={currentOpt()}
                      value={(c) => c.id}
                      label={(c) => `${opt.name || opt.id}: ${c.label}`}
                      appearance="inline"
                      placement="top-start"
                      gutter={6}
                      disabled={props.disabled || saving()}
                      onSelect={(c) => {
                        if (c && c.id !== currentOpt()?.id) void selectConfigOption(opt, c.id)
                      }}
                    />
                  </div>
                </Tooltip>
              </Show>
            )
          }}
        </For>
      </div>
    </Show>
  )
}
