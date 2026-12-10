import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { Checkbox } from "@opencode/ui/checkbox"
import { Loader } from "@opencode/ui/loader"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { For, Show, createMemo, createSignal, onCleanup, onMount, type JSX } from "solid-js"
import { useQueryClient } from "@tanstack/solid-query"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { formatServerError } from "@/runtime/server/errors"
import { SettingsList } from "@/settings/list"
import { SettingsRow } from "@/settings/row"
import { showToast } from "@/shell/notifications/toast"

type ConflictMode = "skip" | "update" | "overwrite"

export function SettingsMigration(props: { headerAction?: JSX.Element }) {
  const language = useLanguage()
  const sdk = useServerSDK()
  const data = useData()
  const queryClient = useQueryClient()
  const api = sdk.api.migration.coddy

  type ScanResult = Awaited<ReturnType<typeof api.scan>>
  type JobState = Awaited<ReturnType<typeof api.status>>

  const [sourceDir, setSourceDir] = createSignal("")
  const [includeSubagents, setIncludeSubagents] = createSignal(true)
  const [includeArchived, setIncludeArchived] = createSignal(true)
  const [includeScheduler, setIncludeScheduler] = createSignal(false)
  const [mode, setMode] = createSignal<ConflictMode>("skip")

  const [scanning, setScanning] = createSignal(false)
  const [starting, setStarting] = createSignal(false)
  const [scanResult, setScanResult] = createSignal<ScanResult>()
  const [job, setJob] = createSignal<JobState>({ status: "idle", done: 0, total: 0 })
  const [error, setError] = createSignal<string>()
  const [selectedCWDs, setSelectedCWDs] = createSignal<Set<string>>(new Set())
  const [projectFilter, setProjectFilter] = createSignal("")

  const controller = new AbortController()
  let pollTimer: number | undefined
  let pollGeneration = 0
  const stopPolling = () => {
    pollGeneration += 1
    if (pollTimer !== undefined) {
      window.clearTimeout(pollTimer)
      pollTimer = undefined
    }
  }
  onCleanup(() => {
    stopPolling()
    controller.abort()
  })

  const importing = () => starting() || job().status === "running"

  const scan = async (overrideDir?: string) => {
    if (scanning() || importing()) return
    const target = overrideDir !== undefined ? overrideDir : sourceDir()
    setScanning(true)
    setError(undefined)
    try {
      const res = await api.scan(
        {
          sourceDir: target.trim() || undefined,
          includeSubagents: includeSubagents(),
          includeArchived: includeArchived(),
          includeScheduler: includeScheduler(),
        },
        { signal: controller.signal },
      )
      setScanResult(res)
      if (!target.trim() && res.sourceDir) {
        setSourceDir(res.sourceDir)
      }
      setSelectedCWDs(new Set(res.projects.map((p) => p.cwd)))
    } catch (err) {
      if (!controller.signal.aborted) {
        setError(formatServerError(err, language.t))
      }
    } finally {
      if (!controller.signal.aborted) setScanning(false)
    }
  }

  const startPolling = (dir: string) => {
    stopPolling()
    const gen = pollGeneration
    let failures = 0
    const poll = async () => {
      if (controller.signal.aborted || gen !== pollGeneration) return
      try {
        const next = await api.status(undefined, { signal: controller.signal })
        if (controller.signal.aborted || gen !== pollGeneration) return
        failures = 0
        setJob(next)
        if (next.status === "running") {
          pollTimer = window.setTimeout(() => void poll(), 500)
          return
        }
        stopPolling()
        if (next.status === "completed" && next.result) {
          showToast({
            variant: next.result.failed > 0 ? "default" : "success",
            title: language.t("settings.migration.doneToast", {
              imported: next.result.imported,
              updated: next.result.updated,
              skipped: next.result.skipped,
            }),
          })
          void data.project.sync().catch(() => undefined)
          void queryClient.invalidateQueries().catch(() => undefined)
          void scan(dir)
        } else if (next.status === "failed") {
          const msg = next.error || language.t("common.requestFailed")
          setError(msg)
          showToast({ variant: "error", title: msg })
        }
      } catch (err) {
        if (controller.signal.aborted || gen !== pollGeneration) return
        failures += 1
        if (failures < 5) {
          pollTimer = window.setTimeout(() => void poll(), 500 * failures)
          return
        }
        stopPolling()
        const msg = formatServerError(err, language.t)
        setJob((prev) => ({ ...prev, status: "failed", error: msg }))
        setError(msg)
        showToast({ variant: "error", title: msg })
      }
    }
    pollTimer = window.setTimeout(() => void poll(), 500)
  }

  onMount(() => {
    void api
      .status(undefined, { signal: controller.signal })
      .then((current) => {
        if (controller.signal.aborted) return
        setJob(current)
        if (current.status === "running") {
          startPolling(current.sourceDir || sourceDir())
        } else {
          void scan()
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) void scan()
      })
  })

  const runImport = async () => {
    const current = scanResult()
    const dir = sourceDir().trim() || current?.sourceDir || ""
    if (!dir || importing() || scanning()) return
    const chosen = Array.from(selectedCWDs())
    if (current && current.projects.length > 0 && chosen.length === 0) return

    setStarting(true)
    setError(undefined)
    try {
      const allSelected = !!current && chosen.length === current.projects.length
      const started = await api.run(
        {
          sourceDir: dir,
          cwds: allSelected ? undefined : chosen,
          includeSubagents: includeSubagents(),
          includeArchived: includeArchived(),
          includeScheduler: includeScheduler(),
          mode: mode(),
        },
        { signal: controller.signal },
      )
      setJob(started)
      if (started.status === "running") {
        startPolling(dir)
      }
    } catch (err) {
      if (!controller.signal.aborted) {
        const msg = formatServerError(err, language.t)
        setError(msg)
        showToast({ variant: "error", title: msg })
      }
    } finally {
      if (!controller.signal.aborted) setStarting(false)
    }
  }

  const toggleCWD = (cwd: string, checked: boolean) => {
    setSelectedCWDs((prev) => {
      const next = new Set(prev)
      if (checked) next.add(cwd)
      else next.delete(cwd)
      return next
    })
  }

  const filteredProjects = createMemo(() => {
    const list = scanResult()?.projects ?? []
    const needle = projectFilter().trim().toLowerCase()
    if (!needle) return list
    return list.filter((p) => p.cwd.toLowerCase().includes(needle))
  })

  const selectedSessionTotal = createMemo(() => {
    const list = scanResult()?.projects ?? []
    const picked = selectedCWDs()
    let total = 0
    for (const p of list) {
      if (picked.has(p.cwd)) total += p.sessionCount + p.subagentCount
    }
    return total
  })

  const progressPercent = createMemo(() => {
    const current = job()
    if (current.total <= 0) return 0
    return Math.min(100, Math.round((current.done / current.total) * 100))
  })

  const modeOptions = createMemo(() => [
    { value: "skip" as const, label: language.t("settings.migration.mode.skip") },
    { value: "update" as const, label: language.t("settings.migration.mode.update") },
    { value: "overwrite" as const, label: language.t("settings.migration.mode.overwrite") },
  ])

  const num = (v: number) => new Intl.NumberFormat(language.intl()).format(v)
  const t = language.t

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{t("settings.migration.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{t("settings.migration.description")}</p>
          </div>
          <div class="settings-tab-header-actions">
            {props.headerAction}
            <Button size="small" variant="outline" disabled={scanning() || importing()} onClick={() => void scan()}>
              {scanning() ? t("settings.migration.scanning") : t("settings.migration.scan")}
            </Button>
            <Button
              size="small"
              variant="submit"
              disabled={importing() || scanning() || !sourceDir().trim() || selectedSessionTotal() === 0}
              onClick={() => void runImport()}
            >
              {importing()
                ? t("settings.migration.importing")
                : t("settings.migration.run", { count: selectedSessionTotal() })}
            </Button>
          </div>
        </div>
      </div>

      <div class="settings-tab-body">
        <div class="flex flex-col gap-6">
          <Show when={error()}>
            {(msg) => (
              <div
                role="alert"
                class="rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3.5 py-2.5 text-13-regular text-v2-state-fg-danger"
              >
                {msg()}
              </div>
            )}
          </Show>

          <Show when={importing()}>
            <section
              role="status"
              class="flex flex-col gap-2 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-4"
            >
              <div class="flex items-center justify-between gap-2 text-13-medium text-v2-text-text-strong">
                <span class="inline-flex items-center gap-2">
                  <Loader />
                  <span>
                    {t("settings.migration.progress", {
                      done: num(job().done),
                      total: num(job().total),
                    })}
                  </span>
                </span>
                <span class="tabular-nums text-12-regular text-v2-text-text-muted">{progressPercent()}%</span>
              </div>
              <div class="h-1.5 overflow-hidden rounded-full bg-v2-background-bg-base">
                <div
                  class="h-full rounded-full bg-v2-text-text-accent transition-all duration-200"
                  style={{ width: `${Math.max(2, progressPercent())}%` }}
                />
              </div>
              <Show when={job().currentTitle}>
                {(title) => <div class="truncate text-11-regular text-v2-text-text-muted">{title()}</div>}
              </Show>
            </section>
          </Show>

          <Show when={job().status === "completed" && job().result}>
            {(res) => (
              <section class="flex flex-col gap-2.5 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-4">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h3 class="m-0 text-13-medium text-v2-text-text-strong">{t("settings.migration.result.title")}</h3>
                  <Badge variant={res().failed > 0 ? "danger" : "accent"}>
                    {res().failed > 0
                      ? t("settings.migration.result.partial", { failed: res().failed })
                      : t("settings.migration.result.success")}
                  </Badge>
                </div>
                <p class="m-0 text-12-regular text-v2-text-text-muted">
                  {t("settings.migration.result.summary", {
                    imported: num(res().imported),
                    updated: num(res().updated),
                    skipped: num(res().skipped),
                    entries: num(res().entriesWritten),
                    media: num(res().mediaSaved),
                    projects: num(res().projectsResolved),
                  })}
                </p>
                <Show when={res().errors.length > 0}>
                  <ul class="m-0 flex max-h-40 list-none flex-col gap-1 overflow-y-auto rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-background-bg-base p-2 text-12-regular text-v2-state-fg-danger">
                    <For each={res().errors}>
                      {(item) => (
                        <li>
                          <code>{item.sourceId}</code>
                          {item.title ? ` (${item.title})` : ""}: {item.error}
                        </li>
                      )}
                    </For>
                  </ul>
                </Show>
              </section>
            )}
          </Show>

          <section class="settings-section">
            <h3 class="settings-section-title">{t("settings.migration.section.source")}</h3>
            <SettingsList>
              <div class="flex flex-col gap-2.5 border-b-[0.5px] border-v2-border-border-base py-3">
                <div class="flex flex-wrap items-center gap-2">
                  <TextInput
                    class="!w-full min-w-0 flex-1"
                    disabled={scanning() || importing()}
                    placeholder="/opt/coddy/home/sessions"
                    value={sourceDir()}
                    onInput={(e) => setSourceDir(e.currentTarget.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault()
                        void scan()
                      }
                    }}
                  />
                </div>
                <Show when={(scanResult()?.candidates.length ?? 0) > 0}>
                  <div class="flex flex-wrap items-center gap-1.5 text-11-regular text-v2-text-text-muted">
                    <span>{t("settings.migration.detected")}</span>
                    <For each={scanResult()?.candidates ?? []}>
                      {(cand) => (
                        <Button
                          size="small"
                          class="max-w-full"
                          variant={sourceDir() === cand.path ? "neutral" : "ghost-muted"}
                          disabled={scanning() || importing()}
                          onClick={() => {
                            setSourceDir(cand.path)
                            void scan(cand.path)
                          }}
                        >
                          <span class="min-w-0 truncate font-mono">{cand.path}</span>
                          <span class="shrink-0 opacity-70">({cand.sessionCount})</span>
                        </Button>
                      )}
                    </For>
                  </div>
                </Show>
              </div>

              <SettingsRow
                title={t("settings.migration.mode.label")}
                description={t("settings.migration.mode.description")}
              >
                <Select
                  appearance="base"
                  class="w-full sm:w-60"
                  disabled={importing()}
                  options={modeOptions()}
                  current={modeOptions().find((o) => o.value === mode()) ?? modeOptions()[0]}
                  value={(o) => o.value}
                  label={(o) => o.label}
                  onSelect={(o) => o && setMode(o.value)}
                />
              </SettingsRow>

              <SettingsRow
                title={t("settings.migration.includeSubagents")}
                description={t("settings.migration.includeSubagents.description")}
              >
                <Switch
                  hideLabel
                  checked={includeSubagents()}
                  disabled={scanning() || importing()}
                  onChange={(checked) => {
                    setIncludeSubagents(checked)
                    void scan()
                  }}
                >
                  {t("settings.migration.includeSubagents")}
                </Switch>
              </SettingsRow>

              <SettingsRow
                title={t("settings.migration.includeArchived")}
                description={t("settings.migration.includeArchived.description")}
              >
                <Switch
                  hideLabel
                  checked={includeArchived()}
                  disabled={scanning() || importing()}
                  onChange={(checked) => {
                    setIncludeArchived(checked)
                    void scan()
                  }}
                >
                  {t("settings.migration.includeArchived")}
                </Switch>
              </SettingsRow>

              <SettingsRow
                title={t("settings.migration.includeScheduler")}
                description={t("settings.migration.includeScheduler.description")}
              >
                <Switch
                  hideLabel
                  checked={includeScheduler()}
                  disabled={scanning() || importing()}
                  onChange={(checked) => {
                    setIncludeScheduler(checked)
                    void scan()
                  }}
                >
                  {t("settings.migration.includeScheduler")}
                </Switch>
              </SettingsRow>
            </SettingsList>
          </section>

          <Show when={scanning() && !scanResult()}>
            <div class="flex items-center justify-center gap-2 py-8 text-13-regular text-v2-text-text-muted">
              <Loader />
              <span>{t("settings.migration.scanning")}</span>
            </div>
          </Show>

          <Show when={scanResult()}>
            {(scanData) => (
              <section class="settings-section">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h3 class="settings-section-title">{t("settings.migration.section.preview")}</h3>
                  <Show when={scanData().schedulerSkipped > 0}>
                    <span class="text-11-regular text-v2-text-text-muted">
                      {t("settings.migration.schedulerSkipped", { count: scanData().schedulerSkipped })}
                    </span>
                  </Show>
                </div>

                <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
                  <div class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2.5">
                    <div class="text-11-regular text-v2-text-text-muted">{t("settings.migration.stat.sessions")}</div>
                    <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                      {num(scanData().totalSessions)}
                    </div>
                  </div>
                  <div class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2.5">
                    <div class="text-11-regular text-v2-text-text-muted">{t("settings.migration.stat.subagents")}</div>
                    <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                      {num(scanData().subagentSessions)}
                    </div>
                  </div>
                  <div class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2.5">
                    <div class="text-11-regular text-v2-text-text-muted">{t("settings.migration.stat.messages")}</div>
                    <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                      {num(scanData().totalMessages)}
                    </div>
                  </div>
                  <div class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2.5">
                    <div class="text-11-regular text-v2-text-text-muted">{t("settings.migration.stat.imported")}</div>
                    <div class="mt-0.5 text-15-medium tabular-nums text-v2-text-text-strong">
                      {num(scanData().alreadyImported)}
                      <Show when={scanData().updatable > 0}>
                        <span class="ml-1 text-11-regular text-v2-text-text-accent">
                          ({t("settings.migration.stat.updatable", { count: scanData().updatable })})
                        </span>
                      </Show>
                    </div>
                  </div>
                </div>

                <Show
                  when={scanData().projects.length > 0}
                  fallback={
                    <SettingsList>
                      <div class="py-5 text-13-regular text-v2-text-text-muted">
                        {t("settings.migration.empty")}
                      </div>
                    </SettingsList>
                  }
                >
                  <div class="flex flex-wrap items-center gap-2">
                    <TextInput
                      appearance="small"
                      class="w-full min-w-0 flex-1 sm:w-auto sm:min-w-[180px]"
                      placeholder={t("settings.migration.filterProjects")}
                      value={projectFilter()}
                      onInput={(e) => setProjectFilter(e.currentTarget.value)}
                    />
                    <Button
                      size="small"
                      variant="ghost-muted"
                      onClick={() => setSelectedCWDs(new Set(scanData().projects.map((p) => p.cwd)))}
                    >
                      {t("settings.migration.selectAll")}
                    </Button>
                    <Button size="small" variant="ghost-muted" onClick={() => setSelectedCWDs(new Set<string>())}>
                      {t("settings.migration.clearAll")}
                    </Button>
                  </div>

                  <SettingsList>
                    <div class="max-h-96 divide-y divide-v2-border-border-muted overflow-y-auto" data-scrollable>
                      <For each={filteredProjects()}>
                        {(proj) => (
                          <div class="flex flex-wrap items-center justify-between gap-2 py-2.5">
                            <div class="min-w-0 basis-full sm:basis-0 sm:flex-1">
                              <Checkbox
                                appearance="compact"
                                checked={selectedCWDs().has(proj.cwd)}
                                disabled={importing()}
                                onChange={(checked) => toggleCWD(proj.cwd, checked)}
                              >
                                <span
                                  class="block truncate font-mono text-12-regular text-v2-text-text-strong"
                                  title={proj.cwd}
                                >
                                  {proj.cwd}
                                </span>
                              </Checkbox>
                            </div>
                            <div class="flex shrink-0 flex-wrap items-center gap-1.5 text-11-regular text-v2-text-text-muted tabular-nums">
                              <Badge variant="subtle">
                                {t("settings.migration.project.sessions", { count: proj.sessionCount })}
                              </Badge>
                              <Show when={proj.subagentCount > 0}>
                                <Badge variant="neutral">
                                  +{proj.subagentCount} {t("settings.migration.project.subagents")}
                                </Badge>
                              </Show>
                              <span>{t("settings.migration.project.messages", { count: num(proj.messageCount) })}</span>
                              <Show when={proj.alreadyImported > 0}>
                                <Badge variant="accent">
                                  {t("settings.migration.project.imported", { count: proj.alreadyImported })}
                                </Badge>
                              </Show>
                            </div>
                          </div>
                        )}
                      </For>
                    </div>
                  </SettingsList>
                </Show>
              </section>
            )}
          </Show>
        </div>
      </div>
    </>
  )
}
