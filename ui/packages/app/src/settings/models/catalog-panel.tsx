import { Button } from "@opencode/ui/button"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Loader } from "@opencode/ui/loader"
import { Switch } from "@opencode/ui/switch"
import { Tooltip } from "@opencode/ui/tooltip"
import type { ModelCatalogStatus } from "@opencode/client/heyapi"
import { type Component, createMemo, createSignal, onMount, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"

export function formatContextCompact(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return "—"
  if (tokens >= 1_000_000) {
    const m = tokens / 1_000_000
    // Common binary 1M (1,048,576) and decimal 1M (1,000,000) both display cleanly as 1M.
    if (tokens >= 990_000 && tokens <= 1_060_000) return "1M"
    if (tokens >= 2_000_000 && tokens <= 2_120_000) return "2M"
    return `${Number(m.toFixed(1))}M`
  }
  if (tokens >= 1_000) {
    const k = Math.round(tokens / 1_000)
    return `${k}K`
  }
  return String(tokens)
}

export const ModelCatalogPanel: Component = () => {
  const language = useLanguage()
  const serverSdk = useServerSDK()

  const [status, setStatus] = createSignal<ModelCatalogStatus>()
  const [loading, setLoading] = createSignal(true)
  const [toggling, setToggling] = createSignal(false)
  const [syncing, setSyncing] = createSignal(false)
  const [exporting, setExporting] = createSignal(false)
  const [importing, setImporting] = createSignal(false)
  const [resetting, setResetting] = createSignal(false)
  const [expanded, setExpanded] = createSignal(false)

  let fileInputRef: HTMLInputElement | undefined

  const refreshStatus = async () => {
    try {
      const res = await serverSdk.api.model.catalog.get()
      if (res) setStatus(res)
    } catch {
      // Non-fatal: keep panel resilient when server is reloading.
    } finally {
      setLoading(false)
    }
  }

  onMount(() => {
    void refreshStatus()
  })

  const sourceLabel = createMemo(() => {
    const src = status()?.source
    if (src === "models.dev") return language.t("settings.models.catalog.source.modelsDev")
    if (src === "imported") return language.t("settings.models.catalog.source.imported")
    return language.t("settings.models.catalog.source.embedded")
  })

  const updatedLabel = createMemo(() => {
    const ts = status()?.updated_at
    if (!ts || ts <= 0) return ""
    try {
      return new Intl.DateTimeFormat(language.intl(), {
        dateStyle: "short",
        timeStyle: "short",
      }).format(new Date(ts))
    } catch {
      return new Date(ts).toLocaleString()
    }
  })

  const busy = () => syncing() || importing() || resetting() || status()?.syncing

  const handleToggleAutoSync = async (checked: boolean) => {
    if (toggling()) return
    setToggling(true)
    try {
      const res = await serverSdk.api.model.catalog.config.update({ auto_sync: checked })
      if (res) setStatus(res)
      showToast({
        variant: "success",
        title: language.t(
          checked ? "settings.models.catalog.autoSyncEnabled" : "settings.models.catalog.autoSyncDisabled",
        ),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setToggling(false)
    }
  }

  const handleSyncNow = async () => {
    if (busy()) return
    setSyncing(true)
    try {
      const res = await serverSdk.api.model.catalog.sync()
      if (res) {
        setStatus(res)
        showToast({
          variant: "success",
          title: language.t("settings.models.catalog.synced", { count: res.model_count }),
        })
      }
    } catch (error) {
      await refreshStatus()
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setSyncing(false)
    }
  }

  const handleExport = async () => {
    if (exporting()) return
    setExporting(true)
    try {
      const doc = await serverSdk.api.model.catalog.export()
      if (!doc) return
      const payload = JSON.stringify(doc, null, 2) + "\n"
      const blob = new Blob([payload], { type: "application/json" })
      const url = URL.createObjectURL(blob)
      const link = document.createElement("a")
      link.href = url
      link.download = "pinecode-models-catalog.json"
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
      URL.revokeObjectURL(url)

      showToast({
        variant: "success",
        title: language.t("settings.models.catalog.exported", {
          count: Object.keys(doc.models ?? {}).length,
        }),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setExporting(false)
    }
  }

  const handleImportFile = async (file: File | undefined) => {
    if (!file || busy()) return
    setImporting(true)
    try {
      const raw = await file.text()
      const res = await serverSdk.api.model.catalog.import({ raw, mode: "merge" })
      if (res) {
        setStatus(res)
        showToast({
          variant: "success",
          title: language.t("settings.models.catalog.imported", { count: res.model_count }),
        })
      }
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setImporting(false)
      if (fileInputRef) fileInputRef.value = ""
    }
  }

  const handleReset = async () => {
    if (busy()) return
    setResetting(true)
    try {
      const res = await serverSdk.api.model.catalog.reset()
      if (res) setStatus(res)
      showToast({
        variant: "success",
        title: language.t("settings.models.catalog.resetDone"),
      })
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setResetting(false)
    }
  }

  return (
    <section
      class="rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-3 py-2"
      data-testid="model-catalog-panel"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 gap-y-0.5">
          <span class="text-12-medium text-v2-text-text-strong">{language.t("settings.models.catalog.title")}</span>
          <Show
            when={status()}
            fallback={
              <span class="text-11-regular text-v2-text-text-muted">
                {language.t("common.loading")}
                {language.t("common.loading.ellipsis")}
              </span>
            }
          >
            {(st) => (
              <span class="min-w-0 truncate text-11-regular text-v2-text-text-muted" data-testid="model-catalog-summary">
                {language.t("settings.models.catalog.summary", {
                  source: sourceLabel(),
                  count: st().model_count,
                  fallback: formatContextCompact(st().default_context_window),
                })}
                <Show when={updatedLabel()}>
                  {(ts) => ` · ${language.t("settings.models.catalog.updatedAt", { time: ts() })}`}
                </Show>
              </span>
            )}
          </Show>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <Tooltip placement="top" gutter={4} value={language.t("settings.models.catalog.autoSync.description")}>
            <div class="flex items-center gap-1.5">
              <span class="text-11-regular text-v2-text-text-muted">
                {language.t("settings.models.catalog.autoSync.title")}
              </span>
              <Switch
                hideLabel
                checked={status()?.auto_sync ?? true}
                disabled={loading() || toggling()}
                onChange={(checked) => void handleToggleAutoSync(checked)}
                aria-label={language.t("settings.models.catalog.autoSync.title")}
                data-testid="model-catalog-autosync-switch"
              >
                {language.t("settings.models.catalog.autoSync.title")}
              </Switch>
            </div>
          </Tooltip>
          <Button
            size="small"
            variant="ghost-muted"
            disabled={busy()}
            data-action="model-catalog-sync"
            onClick={() => void handleSyncNow()}
          >
            <Show when={syncing() || status()?.syncing}>
              <Loader />
            </Show>
            {language.t(
              syncing() || status()?.syncing
                ? "settings.models.catalog.syncing"
                : "settings.models.catalog.syncNow",
            )}
          </Button>
          <IconButton
            size="small"
            variant="ghost-muted"
            aria-expanded={expanded()}
            aria-label={language.t("settings.models.catalog.title")}
            icon={<Icon name={expanded() ? "chevron-down" : "chevron-right"} size="small" />}
            onClick={() => setExpanded((prev) => !prev)}
          />
        </div>
      </div>

      <Show when={status()?.last_error}>
        {(err) => (
          <div
            class="mt-2 rounded bg-v2-state-bg-warning-subtle px-2.5 py-1 text-11-regular text-v2-state-fg-warning"
            data-testid="model-catalog-offline-note"
          >
            {language.t("settings.models.catalog.offlineNote", { error: err() })}
          </div>
        )}
      </Show>

      <Show when={expanded()}>
        <div class="mt-2 flex flex-col gap-1.5 border-t border-v2-border-border-muted pt-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              size="small"
              variant="ghost-muted"
              disabled={exporting()}
              data-action="model-catalog-export"
              onClick={() => void handleExport()}
            >
              {language.t("settings.models.catalog.export")}
            </Button>

            <Button
              size="small"
              variant="ghost-muted"
              disabled={busy()}
              data-action="model-catalog-import"
              onClick={() => fileInputRef?.click()}
            >
              <Show when={importing()}>
                <Loader />
              </Show>
              {language.t(
                importing() ? "settings.models.catalog.importing" : "settings.models.catalog.import",
              )}
            </Button>

            <Show when={(status()?.override_count ?? 0) > 0 || (status()?.source && status()?.source !== "embedded")}>
              <Button
                size="small"
                variant="ghost-muted"
                disabled={busy()}
                data-action="model-catalog-reset"
                onClick={() => void handleReset()}
              >
                {language.t("settings.models.catalog.reset")}
              </Button>
            </Show>

            <input
              ref={fileInputRef}
              type="file"
              accept="application/json,.json"
              class="hidden"
              data-testid="model-catalog-import-input"
              onChange={(e) => void handleImportFile(e.currentTarget.files?.[0])}
            />
          </div>
          <span class="text-11-regular text-v2-text-text-faint">
            {language.t("settings.models.catalog.importHint")}
          </span>
        </div>
      </Show>
    </section>
  )
}
