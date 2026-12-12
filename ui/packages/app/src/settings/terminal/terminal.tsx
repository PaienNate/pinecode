import { type ConfigShellTestCheck, type ConfigShellTestResult, type TerminalSession } from "@opencode/client/promise"
import {
  TerminalViewport,
  type TerminalViewportHandle,
  type TerminalViewportLabels,
} from "@opencode/gui-plugins/terminal-viewport"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { skipToken, useQuery, useQueryClient } from "@tanstack/solid-query"
import { createMemo, createSignal, For, onCleanup, Show, type Component, type JSX } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { type ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { createServerShellController } from "@/settings/general/controllers"
import { ShellSetting } from "@/settings/general/general"
import { SettingsList } from "@/settings/list"
import { errorMessage } from "@/shell/layout/helpers"
import { showToast } from "@/shell/notifications/toast"
import { EgressSettingsSection } from "./egress-section"
import "@/settings/settings.css"

type ProbeMode = "all" | "basic" | "pty"

export const SettingsTerminal: Component<{
  server: ServerConnection.Any
  directory?: string
  active: boolean
  headerAction?: JSX.Element
}> = (props) => {
  const language = useLanguage()
  const queryClient = useQueryClient()
  const serverCtx = useServerCtx(() => props.server)
  const shellController = createServerShellController(() => props.server)

  const [testingMode, setTestingMode] = createSignal<ProbeMode | undefined>(undefined)
  const [testResult, setTestResult] = createSignal<ConfigShellTestResult | undefined>(undefined)

  const [sandboxSession, setSandboxSession] = createSignal<TerminalSession | undefined>(undefined)
  const [sandboxBusy, setSandboxBusy] = createSignal(false)
  const [closingSessionId, setClosingSessionId] = createSignal<string | undefined>(undefined)
  let viewportHandle: TerminalViewportHandle | undefined
  let disposed = false

  const sessionsQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ctx ? ctx.sdk.api.terminal.list.queryKey() : (["terminal.list", "disconnected"] as const),
      queryFn: ctx && props.active ? () => ctx.sdk.api.terminal.list() : skipToken,
      refetchInterval: props.active ? 5000 : false,
    }
  })

  const sessions = createMemo<TerminalSession[]>(() =>
    sessionsQuery.isPending ? [] : (sessionsQuery.data?.data ?? []),
  )

  const targetShellLabel = createMemo(() => {
    const current = shellController.current()
    if (!current) {
      const autoPortable = shellController.shells().find((item) => item.portable && item.acceptable)
      if (autoPortable) {
        return language.t("settings.general.row.shell.autoDefaultPortable", { name: autoPortable.name })
      }
      return language.t("settings.general.row.shell.autoDefault")
    }
    const matched = shellController.shells().find((item) => item.path === current || item.name === current)
    return matched ? `${matched.name} (${matched.path})` : current
  })

  const handleRescan = async () => {
    const shells = await shellController.rescan()
    if (!shells) return
    const portable = shells.filter((item) => Boolean(item.portable)).length
    showToast({
      variant: "success",
      title: language.t("settings.terminal.shell.rescanDone", {
        total: shells.length,
        portable,
      }),
    })
  }

  const handleRunDiagnostics = async (mode: ProbeMode) => {
    const ctx = serverCtx()
    if (!ctx || testingMode()) return
    setTestingMode(mode)
    try {
      const result = await ctx.sdk.api.config.shell.test({
        mode,
        shell: shellController.current() || undefined,
      })
      setTestResult(result)
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    } finally {
      setTestingMode(undefined)
    }
  }

  const invalidateSessions = () => {
    const ctx = serverCtx()
    if (!ctx) return
    void queryClient.invalidateQueries({ queryKey: ctx.sdk.api.terminal.list.queryKey() })
  }

  const stopSandbox = async (silent = false) => {
    const current = sandboxSession()
    const ctx = serverCtx()
    setSandboxSession(undefined)
    viewportHandle = undefined
    if (!current || !ctx) return
    try {
      await ctx.sdk.api.terminal.delete({ id: current.id })
    } catch (err) {
      if (!silent) {
        showToast({
          variant: "error",
          title: language.t("common.requestFailed"),
          description: errorMessage(err, ""),
        })
      }
    } finally {
      invalidateSessions()
    }
  }

  const startSandbox = async () => {
    const ctx = serverCtx()
    if (!ctx || sandboxBusy()) return
    setSandboxBusy(true)
    try {
      if (sandboxSession()) {
        await stopSandbox(true)
      }
      const created = await ctx.sdk.api.terminal.create({
        directory: props.directory ?? "",
        shell: shellController.current() || undefined,
        cols: 96,
        rows: 16,
        title: language.t("settings.terminal.section.sandbox"),
      })
      if (disposed) {
        void ctx.sdk.api.terminal.delete({ id: created.id }).catch(() => undefined)
        return
      }
      setSandboxSession(created)
      invalidateSessions()
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    } finally {
      setSandboxBusy(false)
    }
  }

  const handleCloseSession = async (id: string) => {
    const ctx = serverCtx()
    if (!ctx || closingSessionId()) return
    setClosingSessionId(id)
    try {
      await ctx.sdk.api.terminal.delete({ id })
      if (sandboxSession()?.id === id) {
        setSandboxSession(undefined)
        viewportHandle = undefined
      }
      showToast({
        variant: "success",
        title: language.t("settings.terminal.sessions.closed"),
      })
      invalidateSessions()
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    } finally {
      setClosingSessionId(undefined)
    }
  }

  onCleanup(() => {
    disposed = true
    const current = sandboxSession()
    const ctx = serverCtx()
    if (current && ctx) {
      void ctx.sdk.api.terminal.delete({ id: current.id }).catch(() => undefined)
    }
  })

  const viewportLabels = createMemo<TerminalViewportLabels>(() => ({
    searchPlaceholder: language.t("settings.terminal.sandbox.searchPlaceholder"),
    searchPrevious: language.t("settings.terminal.sandbox.searchPrevious"),
    searchNext: language.t("settings.terminal.sandbox.searchNext"),
    close: language.t("common.close"),
    disconnected: language.t("settings.terminal.sandbox.disconnected"),
    reconnect: language.t("settings.terminal.sandbox.reconnect"),
    exited: (code) => language.t("settings.terminal.sandbox.exited", { code }),
  }))

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.terminal.title")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">{language.t("settings.terminal.description")}</span>
          </div>
          <Show when={props.headerAction}>
            <div class="settings-tab-header-actions">{props.headerAction}</div>
          </Show>
        </div>
      </div>

      <div class="settings-tab-body settings-tab-body--sectioned">
        <section class="settings-section">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="settings-section-title">{language.t("settings.terminal.section.shell")}</h3>
            <Button
              size="small"
              variant="neutral"
              disabled={shellController.rescanning()}
              onClick={() => void handleRescan()}
            >
              {shellController.rescanning()
                ? language.t("settings.terminal.shell.rescanning")
                : language.t("settings.terminal.shell.rescan")}
            </Button>
          </div>
          <SettingsList>
            <ShellSetting controller={shellController} />
          </SettingsList>
        </section>

        <EgressSettingsSection server={props.server} active={props.active} />

        <section class="settings-section" data-action="settings-terminal-diagnostics">
          <h3 class="settings-section-title">{language.t("settings.terminal.section.diagnostics")}</h3>
          <div class="flex flex-col gap-3 rounded-lg border border-v2-border-border-base bg-v2-surface-surface-base/70 p-4">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="flex min-w-0 flex-col gap-1">
                <span class="text-12-regular text-v2-text-text-muted">
                  {language.t("settings.terminal.diagnostics.description")}
                </span>
                <span class="font-mono text-11-regular text-v2-text-text-base break-all">
                  {language.t("settings.terminal.diagnostics.target", { name: targetShellLabel() })}
                </span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <Button
                  size="small"
                  variant="contrast"
                  disabled={Boolean(testingMode())}
                  onClick={() => void handleRunDiagnostics("all")}
                >
                  {testingMode() === "all"
                    ? language.t("settings.terminal.diagnostics.running")
                    : language.t("settings.terminal.diagnostics.runAll")}
                </Button>
                <Button
                  size="small"
                  variant="neutral"
                  disabled={Boolean(testingMode())}
                  onClick={() => void handleRunDiagnostics("basic")}
                >
                  {testingMode() === "basic"
                    ? language.t("settings.terminal.diagnostics.running")
                    : language.t("settings.terminal.diagnostics.runBasic")}
                </Button>
                <Button
                  size="small"
                  variant="neutral"
                  disabled={Boolean(testingMode())}
                  onClick={() => void handleRunDiagnostics("pty")}
                >
                  {testingMode() === "pty"
                    ? language.t("settings.terminal.diagnostics.running")
                    : language.t("settings.terminal.diagnostics.runPty")}
                </Button>
              </div>
            </div>

            <Show
              when={testResult()}
              fallback={
                <p class="m-0 text-11-regular text-v2-text-text-muted">
                  {language.t("settings.terminal.diagnostics.emptyHint")}
                </p>
              }
            >
              {(result) => (
                <div class="flex flex-col gap-3">
                  <div class="flex flex-wrap items-center gap-1.5 text-11-regular text-v2-text-text-muted">
                    <Badge variant="subtle">{result().hostOS}</Badge>
                    <Badge variant="neutral">{result().shellKind}</Badge>
                    <Show when={result().portable}>
                      <Badge variant="accent">{language.t("settings.general.row.shell.portableBadge")}</Badge>
                    </Show>
                    <code class="select-all break-all text-11-regular text-v2-text-text-base">
                      {result().shellPath}
                    </code>
                  </div>

                  <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
                    <Show when={result().basic}>
                      {(check) => (
                        <DiagnosticResultCard
                          title={language.t("settings.terminal.diagnostics.basicTitle")}
                          check={check()}
                        />
                      )}
                    </Show>
                    <Show when={result().pty}>
                      {(check) => (
                        <DiagnosticResultCard
                          title={language.t("settings.terminal.diagnostics.ptyTitle")}
                          check={check()}
                        />
                      )}
                    </Show>
                  </div>
                </div>
              )}
            </Show>
          </div>
        </section>

        <section class="settings-section" data-action="settings-terminal-sandbox">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="settings-section-title">{language.t("settings.terminal.section.sandbox")}</h3>
            <Show
              when={sandboxSession()}
              fallback={
                <Button size="small" variant="neutral" disabled={sandboxBusy()} onClick={() => void startSandbox()}>
                  {sandboxBusy()
                    ? language.t("settings.terminal.sandbox.starting")
                    : language.t("settings.terminal.sandbox.start")}
                </Button>
              }
            >
              <div class="flex flex-wrap items-center gap-1.5">
                <Button size="small" variant="neutral" onClick={() => viewportHandle?.clear()}>
                  {language.t("settings.terminal.sandbox.clear")}
                </Button>
                <Button size="small" variant="neutral" onClick={() => viewportHandle?.toggleSearch()}>
                  {language.t("settings.terminal.sandbox.search")}
                </Button>
                <Button size="small" variant="neutral" onClick={() => viewportHandle?.reconnect()}>
                  {language.t("settings.terminal.sandbox.reconnect")}
                </Button>
                <Button size="small" variant="neutral" onClick={() => void stopSandbox()}>
                  {language.t("settings.terminal.sandbox.stop")}
                </Button>
              </div>
            </Show>
          </div>

          <div class="flex flex-col gap-3 rounded-lg border border-v2-border-border-base bg-v2-surface-surface-base/70 p-4">
            <span class="text-12-regular text-v2-text-text-muted">
              {language.t("settings.terminal.sandbox.description")}
            </span>

            <Show when={sandboxSession() && serverCtx() ? { session: sandboxSession()!, url: serverCtx()!.sdk.url } : undefined}>
              {(live) => (
                <div class="flex flex-col overflow-hidden rounded-md border border-v2-border-border-base bg-v2-background-bg-base">
                  <div class="flex items-center justify-between gap-2 border-b border-v2-border-border-base bg-v2-surface-surface-base px-3 py-1.5 text-11-regular text-v2-text-text-muted">
                    <span class="truncate font-mono">
                      {language.t("settings.terminal.sandbox.runningTag", { shell: live().session.shell })}
                    </span>
                    <span class="truncate font-mono text-[10px] opacity-80">{live().session.directory}</span>
                  </div>
                  <div class="flex h-80 min-h-0 w-full flex-col">
                    <TerminalViewport
                      terminalID={live().session.id}
                      serverURL={live().url}
                      active={props.active}
                      visible={props.active}
                      labels={viewportLabels()}
                      onRef={(handle) => {
                        viewportHandle = handle
                      }}
                      onExit={() => invalidateSessions()}
                    />
                  </div>
                </div>
              )}
            </Show>
          </div>
        </section>

        <section class="settings-section">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="settings-section-title">{language.t("settings.terminal.section.sessions")}</h3>
            <Button
              size="small"
              variant="neutral"
              disabled={sessionsQuery.isFetching}
              onClick={() => void sessionsQuery.refetch()}
            >
              {language.t("settings.terminal.sessions.refresh")}
            </Button>
          </div>

          <div class="flex flex-col gap-2 rounded-lg border border-v2-border-border-base bg-v2-surface-surface-base/70 p-4">
            <span class="text-12-regular text-v2-text-text-muted">
              {language.t("settings.terminal.sessions.description")}
            </span>

            <Show
              when={sessions().length > 0}
              fallback={
                <p class="m-0 text-11-regular text-v2-text-text-muted">
                  {language.t("settings.terminal.sessions.empty")}
                </p>
              }
            >
              <ul class="m-0 flex list-none flex-col gap-2 p-0">
                <For each={sessions()}>
                  {(item) => (
                    <li class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-v2-border-border-base bg-v2-background-bg-base/80 px-3 py-2">
                      <div class="flex min-w-0 flex-col gap-0.5">
                        <div class="flex flex-wrap items-center gap-1.5">
                          <span class="text-12-medium text-v2-text-text-base">{item.title || item.shell}</span>
                          <Badge variant={item.status === "running" ? "accent" : "subtle"}>
                            {item.status === "running"
                              ? language.t("settings.terminal.sessions.statusRunning")
                              : language.t("settings.terminal.sessions.statusExited", { code: item.exitCode })}
                          </Badge>
                          <span class="font-mono text-[10px] text-v2-text-text-muted">
                            {item.cols}×{item.rows} · PID {item.pid}
                          </span>
                        </div>
                        <code class="truncate text-11-regular text-v2-text-text-muted">
                          {item.shellPath || item.shell} · {item.directory}
                        </code>
                      </div>
                      <Button
                        size="small"
                        variant="neutral"
                        disabled={closingSessionId() === item.id}
                        onClick={() => void handleCloseSession(item.id)}
                      >
                        {language.t("settings.terminal.sessions.close")}
                      </Button>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          </div>
        </section>
      </div>
    </>
  )
}

const DiagnosticResultCard: Component<{ title: string; check: ConfigShellTestCheck }> = (props) => {
  const language = useLanguage()

  return (
    <div class="flex min-w-0 flex-col gap-2 rounded-md border border-v2-border-border-base bg-v2-background-bg-base/80 p-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="text-12-medium text-v2-text-text-base">{props.title}</span>
        <div class="flex items-center gap-1.5">
          <Badge variant={props.check.ok ? "accent" : "danger"}>
            {props.check.ok
              ? language.t("settings.terminal.diagnostics.pass")
              : language.t("settings.terminal.diagnostics.fail")}
          </Badge>
          <span class="font-mono text-11-regular text-v2-text-text-muted">{props.check.durationMs}ms</span>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <Badge variant="subtle">
          {language.t("settings.terminal.diagnostics.exitCode", { code: props.check.exitCode })}
        </Badge>
        <Badge variant={props.check.utf8Ok ? "neutral" : "danger"}>
          {props.check.utf8Ok
            ? language.t("settings.terminal.diagnostics.utf8Ok")
            : language.t("settings.terminal.diagnostics.utf8Fail")}
        </Badge>
        <Show when={props.check.isTty !== undefined}>
          <Badge variant={props.check.isTty ? "neutral" : "danger"}>
            {props.check.isTty
              ? language.t("settings.terminal.diagnostics.ttyOk")
              : language.t("settings.terminal.diagnostics.ttyFail")}
          </Badge>
        </Show>
        <Show when={props.check.interactiveOk !== undefined}>
          <Badge variant={props.check.interactiveOk ? "neutral" : "danger"}>
            {props.check.interactiveOk
              ? language.t("settings.terminal.diagnostics.interactiveOk")
              : language.t("settings.terminal.diagnostics.interactiveFail")}
          </Badge>
        </Show>
      </div>

      <Show when={props.check.error}>
        {(err) => (
          <div class="rounded border border-v2-border-danger-base/40 bg-v2-surface-danger-base/10 px-2.5 py-1.5 text-11-regular text-v2-text-danger-base">
            {err()}
          </div>
        )}
      </Show>

      <Show when={props.check.output}>
        {(output) => (
          <div class="flex flex-col gap-1">
            <span class="text-[10px] uppercase tracking-wide text-v2-text-text-muted">
              {language.t("settings.terminal.diagnostics.outputLabel")}
            </span>
            <pre class="m-0 max-h-36 overflow-auto rounded border border-v2-border-border-base bg-v2-surface-surface-base px-2.5 py-2 font-mono text-11-regular text-v2-text-text-base whitespace-pre-wrap break-all">
              {output()}
            </pre>
          </div>
        )}
      </Show>
    </div>
  )
}
