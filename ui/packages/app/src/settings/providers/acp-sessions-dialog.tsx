import type { ProviderAcpSessionItem } from "@opencode/client/promise"
import { Badge } from "@opencode/ui/badge"
import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { useNavigate } from "@solidjs/router"
import { createSignal, For, onCleanup, onMount, Show } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useServer } from "@/runtime/server/current"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { sessionHref } from "@/shell/routes/session"

export function ACPSessionsDialog(props: {
  providerID: string
  providerName: string
  directory?: string
}) {
  const dialog = useDialog()
  const language = useLanguage()
  const serverSDK = useServerSDK()
  const server = useServer()
  const navigate = useNavigate()

  const [sessions, setSessions] = createSignal<ProviderAcpSessionItem[]>([])
  const [nextCursor, setNextCursor] = createSignal<string>("")
  const [supportsDelete, setSupportsDelete] = createSignal(false)
  const [loading, setLoading] = createSignal(true)
  const [loadingMore, setLoadingMore] = createSignal(false)
  const [error, setError] = createSignal<string>()
  const [filterByDir, setFilterByDir] = createSignal(Boolean(props.directory))
  const [busyID, setBusyID] = createSignal<string>()

  let abortCtrl: AbortController | undefined
  onCleanup(() => abortCtrl?.abort())

  const load = async (cursor?: string) => {
    abortCtrl?.abort()
    abortCtrl = new AbortController()
    const signal = abortCtrl.signal
    if (cursor) {
      setLoadingMore(true)
    } else {
      setLoading(true)
      setError(undefined)
    }
    try {
      const res = await serverSDK.api.provider.acp.sessions.list(
        {
          providerID: props.providerID,
          directory: filterByDir() ? props.directory : undefined,
          cursor,
        },
        { signal },
      )
      if (signal.aborted) return
      const items = res?.sessions ?? []
      setSessions((prev) => (cursor ? [...prev, ...items] : items))
      setNextCursor(res?.nextCursor ?? "")
      setSupportsDelete(Boolean(res?.supportsDelete))
    } catch (err) {
      if (signal.aborted) return
      setError(formatServerError(err, language.t))
    } finally {
      if (!signal.aborted) {
        setLoading(false)
        setLoadingMore(false)
      }
    }
  }

  onMount(() => {
    void load()
  })

  const toggleFilter = () => {
    setFilterByDir((v) => !v)
    void load()
  }

  const attachSession = async (item: ProviderAcpSessionItem) => {
    if (busyID()) return
    setBusyID(item.acpSessionID)
    try {
      const res = await serverSDK.api.provider.acp.sessions.attach({
        providerID: props.providerID,
        acpSessionID: item.acpSessionID,
        directory: item.cwd || props.directory,
        title: item.title || undefined,
      })
      const targetID = res?.data?.id || item.pinecodeSessionID
      dialog.close()
      if (targetID) {
        navigate(sessionHref(server.key, targetID))
      }
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(err, language.t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  const deleteSession = async (item: ProviderAcpSessionItem) => {
    if (busyID()) return
    setBusyID(item.acpSessionID)
    try {
      await serverSDK.api.provider.acp.sessions.delete({
        providerID: props.providerID,
        acpSessionID: item.acpSessionID,
      })
      setSessions((prev) => prev.filter((s) => s.acpSessionID !== item.acpSessionID))
      showToast({
        variant: "success",
        title: language.t("settings.providers.acp.externalSessions.deleted"),
      })
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(err, language.t),
      })
    } finally {
      setBusyID(undefined)
    }
  }

  return (
    <Dialog size="large">
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("settings.providers.acp.externalSessions.title", { provider: props.providerName })}
          description={language.t("settings.providers.acp.externalSessions.description")}
        />
      </DialogHeader>
      <DialogBody class="flex min-h-0 flex-1 flex-col gap-3 px-4 pb-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <Show when={props.directory}>
            <Button size="small" variant="outline" disabled={loading()} onClick={toggleFilter}>
              {filterByDir()
                ? language.t("settings.providers.acp.externalSessions.showAll")
                : language.t("settings.providers.acp.externalSessions.filterWorkspace")}
            </Button>
          </Show>
          <Button size="small" variant="ghost-muted" disabled={loading()} onClick={() => void load()}>
            {language.t("settings.providers.acp.externalSessions.refresh")}
          </Button>
        </div>

        <Show when={loading()}>
          <div class="py-6 text-center text-13-regular text-v2-text-text-muted">
            {language.t("settings.providers.acp.externalSessions.loading")}
          </div>
        </Show>

        <Show when={!loading() && error()}>
          {(msg) => (
            <div class="rounded-md border border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3 text-12-regular text-v2-state-fg-warning">
              {msg()}
            </div>
          )}
        </Show>

        <Show when={!loading() && !error() && sessions().length === 0}>
          <div class="py-6 text-center text-13-regular text-v2-text-text-muted">
            {language.t("settings.providers.acp.externalSessions.empty")}
          </div>
        </Show>

        <Show when={!loading() && sessions().length > 0}>
          <div class="flex min-h-0 flex-1 flex-col divide-y divide-v2-border-border-muted overflow-y-auto rounded-lg border border-v2-border-border-muted" data-scrollable>
            <For each={sessions()}>
              {(item) => (
                <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 sm:flex-nowrap sm:gap-3 sm:px-3.5">
                  <div class="flex min-w-0 basis-full flex-col gap-0.5 sm:basis-0 sm:flex-1">
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="min-w-0 truncate text-13-medium text-v2-text-text-strong">
                        {item.title?.trim() || item.acpSessionID}
                      </span>
                      <Show when={item.pinecodeSessionID}>
                        <Badge variant="accent">
                          {language.t("settings.providers.acp.externalSessions.linked")}
                        </Badge>
                      </Show>
                    </div>
                    <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-11-regular text-v2-text-text-muted">
                      <span class="min-w-0 max-w-full truncate font-mono">{item.cwd}</span>
                      <Show when={item.updatedAt}>
                        <span class="shrink-0">· {item.updatedAt}</span>
                      </Show>
                    </div>
                  </div>
                  <div class="flex shrink-0 flex-wrap items-center gap-1">
                    <Button
                      size="small"
                      variant="outline"
                      disabled={busyID() === item.acpSessionID}
                      onClick={() => void attachSession(item)}
                    >
                      {item.pinecodeSessionID
                        ? language.t("settings.providers.acp.externalSessions.open")
                        : language.t("settings.providers.acp.externalSessions.attach")}
                    </Button>
                    <Show when={supportsDelete()}>
                      <Button
                        size="small"
                        variant="ghost-danger"
                        disabled={busyID() === item.acpSessionID}
                        onClick={() => void deleteSession(item)}
                      >
                        {language.t("settings.providers.acp.externalSessions.delete")}
                      </Button>
                    </Show>
                  </div>
                </div>
              )}
            </For>
          </div>
        </Show>

        <Show when={nextCursor()}>
          <div class="flex justify-center">
            <Button
              size="small"
              variant="outline"
              disabled={loadingMore()}
              onClick={() => void load(nextCursor())}
            >
              {language.t("settings.providers.acp.externalSessions.loadMore")}
            </Button>
          </div>
        </Show>
      </DialogBody>
      <DialogFooter>
        <Button variant="neutral" onClick={() => dialog.close()}>
          {language.t("common.close")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
