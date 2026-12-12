import {
  type ConfigEgressCredentialInput,
  type ConfigEgressDomainRule,
  type ConfigEgressState,
} from "@opencode/client/promise"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { skipToken, useQuery, useQueryClient } from "@tanstack/solid-query"
import { createEffect, createSignal, For, Show, type Component } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { type ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { SettingsRow } from "@/settings/row"
import { errorMessage } from "@/shell/layout/helpers"
import { showToast } from "@/shell/notifications/toast"

type PolicyOption = {
  id: "allow" | "ask" | "deny"
  labelKey:
    | "settings.terminal.egress.policy.allow"
    | "settings.terminal.egress.policy.ask"
    | "settings.terminal.egress.policy.deny"
}

const POLICY_OPTIONS: readonly PolicyOption[] = [
  { id: "allow", labelKey: "settings.terminal.egress.policy.allow" },
  { id: "ask", labelKey: "settings.terminal.egress.policy.ask" },
  { id: "deny", labelKey: "settings.terminal.egress.policy.deny" },
]

type DraftCredential = {
  name: string
  envName: string
  secret: string
  hasSecret: boolean
  secretPreview: string
  allowedHosts: string
  allowedMethods: string
  allowedPaths: string
}

export const EgressSettingsSection: Component<{ server: ServerConnection.Any; active: boolean }> = (props) => {
  const language = useLanguage()
  const queryClient = useQueryClient()
  const serverCtx = useServerCtx(() => props.server)

  const egressQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ctx ? ctx.sdk.api.config.egress.get.queryKey() : (["config.egress.get", "disconnected"] as const),
      queryFn: ctx && props.active ? () => ctx.sdk.api.config.egress.get() : skipToken,
    }
  })

  const remote = () => (egressQuery.isPending ? undefined : egressQuery.data)

  const [enabled, setEnabled] = createSignal(false)
  const [defaultPolicy, setDefaultPolicy] = createSignal<"allow" | "ask" | "deny">("allow")
  const [rules, setRules] = createSignal<ConfigEgressDomainRule[]>([])
  const [creds, setCreds] = createSignal<DraftCredential[]>([])
  const [saving, setSaving] = createSignal(false)
  const [dirty, setDirty] = createSignal(false)

  const applyRemote = (state: ConfigEgressState) => {
    setEnabled(state.enabled)
    setDefaultPolicy(state.defaultPolicy)
    setRules(state.domainRules.map((item) => ({ ...item })))
    setCreds(
      state.credentials.map((item) => ({
        name: item.name,
        envName: item.envName,
        secret: "",
        hasSecret: item.hasSecret,
        secretPreview: item.secretPreview ?? "",
        allowedHosts: item.allowedHosts.join(", "),
        allowedMethods: (item.allowedMethods ?? []).join(", "),
        allowedPaths: (item.allowedPaths ?? []).join(", "),
      })),
    )
    setDirty(false)
  }

  createEffect(() => {
    const state = remote()
    if (!state || dirty()) return
    applyRemote(state)
  })

  const markDirty = () => setDirty(true)

  const addRule = () => {
    setRules((prev) => [...prev, { pattern: "", effect: "allow" }])
    markDirty()
  }

  const updateRule = (index: number, patch: Partial<ConfigEgressDomainRule>) => {
    setRules((prev) => prev.map((item, i) => (i === index ? { ...item, ...patch } : item)))
    markDirty()
  }

  const removeRule = (index: number) => {
    setRules((prev) => prev.filter((_, i) => i !== index))
    markDirty()
  }

  const addCredential = () => {
    setCreds((prev) => [
      ...prev,
      {
        name: "",
        envName: "",
        secret: "",
        hasSecret: false,
        secretPreview: "",
        allowedHosts: "",
        allowedMethods: "",
        allowedPaths: "",
      },
    ])
    markDirty()
  }

  const updateCredential = (index: number, patch: Partial<DraftCredential>) => {
    setCreds((prev) => prev.map((item, i) => (i === index ? { ...item, ...patch } : item)))
    markDirty()
  }

  const removeCredential = (index: number) => {
    setCreds((prev) => prev.filter((_, i) => i !== index))
    markDirty()
  }

  const splitCSV = (raw: string): string[] =>
    raw
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean)

  const handleSave = async () => {
    const ctx = serverCtx()
    if (!ctx || saving()) return
    setSaving(true)
    try {
      const payloadCreds: ConfigEgressCredentialInput[] = creds()
        .filter((item) => item.envName.trim() !== "")
        .map((item) => ({
          name: item.name.trim() || item.envName.trim(),
          envName: item.envName.trim(),
          secret: item.secret.trim() || undefined,
          allowedHosts: splitCSV(item.allowedHosts),
          allowedMethods: splitCSV(item.allowedMethods),
          allowedPaths: splitCSV(item.allowedPaths),
        }))
      const payloadRules = rules()
        .filter((item) => item.pattern.trim() !== "")
        .map((item) => ({ pattern: item.pattern.trim(), effect: item.effect }))

      const saved = await ctx.sdk.api.config.egress.update({
        enabled: enabled(),
        defaultPolicy: defaultPolicy(),
        domainRules: payloadRules,
        credentials: payloadCreds,
      })
      applyRemote(saved)
      void queryClient.invalidateQueries({ queryKey: ctx.sdk.api.config.egress.get.queryKey() })
      showToast({
        variant: "success",
        title: language.t("settings.terminal.egress.saved"),
      })
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <section class="settings-section" data-action="settings-terminal-egress">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="settings-section-title">{language.t("settings.terminal.section.egress")}</h3>
          <Badge variant={enabled() ? "accent" : "subtle"}>
            {enabled()
              ? language.t("settings.terminal.egress.statusEnabled")
              : language.t("settings.terminal.egress.statusDisabled")}
          </Badge>
        </div>
        <Button size="small" variant="contrast" disabled={saving() || !dirty()} onClick={() => void handleSave()}>
          {saving() ? language.t("common.saving") : language.t("common.save")}
        </Button>
      </div>

      <div class="flex flex-col gap-4 rounded-lg border border-v2-border-border-base bg-v2-surface-surface-base/70 p-4">
        <SettingsRow
          title={language.t("settings.terminal.egress.enable.title")}
          description={language.t("settings.terminal.egress.enable.description")}
        >
          <Switch
            checked={enabled()}
            onChange={(checked) => {
              setEnabled(checked)
              markDirty()
            }}
          />
        </SettingsRow>

        <Show when={remote()?.httpProxyUrl}>
          {(httpUrl) => (
            <div class="flex flex-wrap items-center gap-2 rounded-md border border-v2-border-border-base bg-v2-background-bg-base/70 px-3 py-2 text-11-regular text-v2-text-text-muted">
              <span>HTTP:</span>
              <code class="select-all text-v2-text-text-base">{httpUrl()}</code>
              <Show when={remote()?.socksProxyUrl}>
                {(socksUrl) => (
                  <>
                    <span>· SOCKS5:</span>
                    <code class="select-all text-v2-text-text-base">{socksUrl()}</code>
                  </>
                )}
              </Show>
            </div>
          )}
        </Show>

        <SettingsRow
          title={language.t("settings.terminal.egress.defaultPolicy.title")}
          description={language.t("settings.terminal.egress.defaultPolicy.description")}
        >
          <Select
            options={[...POLICY_OPTIONS]}
            current={POLICY_OPTIONS.find((item) => item.id === defaultPolicy()) ?? POLICY_OPTIONS[0]}
            value={(item) => item.id}
            label={(item) => language.t(item.labelKey)}
            onSelect={(item) => {
              if (!item) return
              setDefaultPolicy(item.id)
              markDirty()
            }}
          />
        </SettingsRow>

        <div class="flex flex-col gap-2 border-t border-v2-border-border-base pt-3">
          <div class="flex items-center justify-between gap-2">
            <div class="flex flex-col gap-0.5">
              <span class="text-12-medium text-v2-text-text-base">
                {language.t("settings.terminal.egress.rules.title")}
              </span>
              <span class="text-11-regular text-v2-text-text-muted">
                {language.t("settings.terminal.egress.rules.description")}
              </span>
            </div>
            <Button size="small" variant="neutral" onClick={addRule}>
              {language.t("settings.terminal.egress.rules.add")}
            </Button>
          </div>

          <Show
            when={rules().length > 0}
            fallback={
              <p class="m-0 text-11-regular text-v2-text-text-muted">
                {language.t("settings.terminal.egress.rules.empty")}
              </p>
            }
          >
            <div class="flex flex-col gap-2">
              <For each={rules()}>
                {(rule, idx) => (
                  <div class="flex flex-wrap items-center gap-2">
                    <input
                      type="text"
                      value={rule.pattern}
                      placeholder="*.github.com"
                      class="h-8 min-w-44 flex-1 rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-2.5 font-mono text-12-regular text-v2-text-text-base outline-none focus:border-v2-border-accent-base"
                      onInput={(e) => updateRule(idx(), { pattern: e.currentTarget.value })}
                    />
                    <Select
                      options={[...POLICY_OPTIONS]}
                      current={POLICY_OPTIONS.find((item) => item.id === rule.effect) ?? POLICY_OPTIONS[0]}
                      value={(item) => item.id}
                      label={(item) => language.t(item.labelKey)}
                      onSelect={(item) => item && updateRule(idx(), { effect: item.id })}
                    />
                    <Button size="small" variant="neutral" onClick={() => removeRule(idx())}>
                      {language.t("common.delete")}
                    </Button>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </div>

        <div class="flex flex-col gap-2 border-t border-v2-border-border-base pt-3">
          <div class="flex items-center justify-between gap-2">
            <div class="flex flex-col gap-0.5">
              <span class="text-12-medium text-v2-text-text-base">
                {language.t("settings.terminal.egress.credentials.title")}
              </span>
              <span class="text-11-regular text-v2-text-text-muted">
                {language.t("settings.terminal.egress.credentials.description")}
              </span>
            </div>
            <Button size="small" variant="neutral" onClick={addCredential}>
              {language.t("settings.terminal.egress.credentials.add")}
            </Button>
          </div>

          <Show
            when={creds().length > 0}
            fallback={
              <p class="m-0 text-11-regular text-v2-text-text-muted">
                {language.t("settings.terminal.egress.credentials.empty")}
              </p>
            }
          >
            <div class="flex flex-col gap-2.5">
              <For each={creds()}>
                {(cred, idx) => (
                  <div class="flex flex-col gap-2 rounded-md border border-v2-border-border-base bg-v2-background-bg-base/80 p-3">
                    <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <input
                        type="text"
                        value={cred.envName}
                        placeholder={language.t("settings.terminal.egress.credentials.envPlaceholder")}
                        class="h-8 rounded-md border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 font-mono text-12-regular text-v2-text-text-base outline-none focus:border-v2-border-accent-base"
                        onInput={(e) => updateCredential(idx(), { envName: e.currentTarget.value })}
                      />
                      <input
                        type="password"
                        value={cred.secret}
                        placeholder={
                          cred.hasSecret
                            ? language.t("settings.terminal.egress.credentials.secretKeep", {
                                preview: cred.secretPreview || "••••",
                              })
                            : language.t("settings.terminal.egress.credentials.secretPlaceholder")
                        }
                        class="h-8 rounded-md border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 font-mono text-12-regular text-v2-text-text-base outline-none focus:border-v2-border-accent-base"
                        onInput={(e) => updateCredential(idx(), { secret: e.currentTarget.value })}
                      />
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                      <input
                        type="text"
                        value={cred.allowedHosts}
                        placeholder={language.t("settings.terminal.egress.credentials.hostsPlaceholder")}
                        class="h-8 min-w-52 flex-1 rounded-md border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 font-mono text-12-regular text-v2-text-text-base outline-none focus:border-v2-border-accent-base"
                        onInput={(e) => updateCredential(idx(), { allowedHosts: e.currentTarget.value })}
                      />
                      <Button size="small" variant="neutral" onClick={() => removeCredential(idx())}>
                        {language.t("common.delete")}
                      </Button>
                    </div>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </div>
      </div>
    </section>
  )
}
