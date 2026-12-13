import { useQuery } from "@tanstack/solid-query"
import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import { createStore } from "solid-js/store"
import IconArrowUp from "~icons/lucide/arrow-up"
import IconCheckCircle2 from "~icons/lucide/check-circle-2"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronUp from "~icons/lucide/chevron-up"
import IconClock from "~icons/lucide/clock"
import IconCopy from "~icons/lucide/copy"
import IconDownload from "~icons/lucide/download"
import IconEye from "~icons/lucide/eye"
import IconEyeOff from "~icons/lucide/eye-off"
import IconFileText from "~icons/lucide/file-text"
import IconFolder from "~icons/lucide/folder"
import IconFolderPlus from "~icons/lucide/folder-plus"
import IconHome from "~icons/lucide/home"
import IconLoader2 from "~icons/lucide/loader-2"
import IconMoreVertical from "~icons/lucide/more-vertical"
import IconPencil from "~icons/lucide/pencil"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconTrash2 from "~icons/lucide/trash-2"
import IconUpload from "~icons/lucide/upload"
import IconXCircle from "~icons/lucide/x-circle"
import { ContextMenu, type ContextMenuEntry } from "./context-menu"
import { getFileVisual } from "./file-icons"
import { FileViewerModal } from "./file-viewer-modal"
import { errorMessage, formatBytes, formatBytesPerSec, formatDateTime, joinRemotePath } from "./format"
import { type SSHLabels } from "./labels"
import { ConfirmDialog, PromptDialog } from "./prompt-dialog"
import { type SSHToastKind } from "./toast"
import { type SSHHighlightFn, type SSHHost, type SSHSFTPEntry, type SSHTransport } from "./types"

type UploadRecord = {
  id: number
  filename: string
  remotePath: string
  size: number
  loaded: number
  percent: number
  bytesPerSec: number
  status: "uploading" | "done" | "error"
  error?: string
  timestamp: number
}

type SFTPPanelProps = {
  transport: SSHTransport
  host?: SSHHost
  path: string
  followCwd: boolean
  labels: SSHLabels
  highlightCode?: SSHHighlightFn
  onNotify: (kind: SSHToastKind, text: string) => void
  onCopy: (text: string, labelOverride?: string) => void
  onPathChange: (nextPath: string) => void
  onToggleFollowCwd: () => void
}

const PATH_HISTORY_PREFIX = "pinecode-ssh-path-history:"
const MAX_PATH_HISTORY = 25
const MAX_UPLOAD_HISTORY = 30

function loadPathHistory(hostId: string): string[] {
  if (!hostId || typeof localStorage === "undefined") return []
  try {
    const raw = localStorage.getItem(PATH_HISTORY_PREFIX + hostId)
    if (!raw) return []
    const parsed = JSON.parse(raw) as unknown
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === "string" && x.length > 0) : []
  } catch {
    return []
  }
}

function savePathHistory(hostId: string, list: string[]) {
  if (!hostId || typeof localStorage === "undefined") return
  try {
    localStorage.setItem(PATH_HISTORY_PREFIX + hostId, JSON.stringify(list.slice(0, MAX_PATH_HISTORY)))
  } catch {
    // ignore storage quota errors
  }
}

export function SFTPPanel(props: SFTPPanelProps) {
  const [pathInput, setPathInput] = createSignal("")
  const [historyOpen, setHistoryOpen] = createSignal(false)
  const [pathHistory, setPathHistory] = createSignal<string[]>([])
  const [showHidden, setShowHidden] = createSignal(false)
  const [dragging, setDragging] = createSignal(false)
  const [selectedPath, setSelectedPath] = createSignal("")
  const [actionError, setActionError] = createSignal("")

  // Upload queue & history (per-file progress, speed, status)
  const [uploads, setUploads] = createStore<UploadRecord[]>([])
  const [uploadsExpanded, setUploadsExpanded] = createSignal(false)
  let nextUploadId = 1

  // Context menu & in-app dialogs
  const [menu, setMenu] = createSignal<{ x: number; y: number; entry?: SSHSFTPEntry } | undefined>(undefined)
  const [mkdirOpen, setMkdirOpen] = createSignal(false)
  const [renamingEntry, setRenamingEntry] = createSignal<SSHSFTPEntry | undefined>(undefined)
  const [deletingEntry, setDeletingEntry] = createSignal<SSHSFTPEntry | undefined>(undefined)

  // File viewer/editor modal state
  const [viewerPath, setViewerPath] = createSignal<string | undefined>(undefined)
  const [viewerContent, setViewerContent] = createSignal("")
  const [viewerTruncated, setViewerTruncated] = createSignal(false)
  const [viewerLoading, setViewerLoading] = createSignal(false)
  const [viewerSaving, setViewerSaving] = createSignal(false)

  let fileInput: HTMLInputElement | undefined
  let pathBoxRef: HTMLDivElement | undefined

  const listing = useQuery(() => ({
    queryKey: ["ssh", props.transport.scopeKey, "sftp", props.host?.id ?? "", props.path] as const,
    queryFn: () => props.transport.sftpList(props.host!.id, props.path),
    enabled: Boolean(props.host?.id),
    retry: false,
  }))

  const data = () => (listing.isPending ? undefined : listing.data)

  // Load persisted path history whenever host changes
  createEffect(() => {
    const hid = props.host?.id ?? ""
    setPathHistory(loadPathHistory(hid))
    setHistoryOpen(false)
  })

  // Record resolved directory into per-host path history & sync input value
  createEffect(() => {
    const resolved = data()?.path
    const hid = props.host?.id ?? ""
    if (resolved !== undefined) {
      setPathInput(resolved)
      if (hid && resolved) {
        setPathHistory((prev) => {
          const next = [resolved, ...prev.filter((p) => p !== resolved)].slice(0, MAX_PATH_HISTORY)
          savePathHistory(hid, next)
          return next
        })
      }
    } else if (props.path) {
      setPathInput(props.path)
    }
  })

  // Close path history dropdown when clicking outside pathBoxRef
  const onDocMouseDown = (e: MouseEvent) => {
    if (historyOpen() && pathBoxRef && !pathBoxRef.contains(e.target as Node)) {
      setHistoryOpen(false)
    }
  }
  window.addEventListener("mousedown", onDocMouseDown)
  onCleanup(() => window.removeEventListener("mousedown", onDocMouseDown))

  const entries = createMemo(() => {
    const raw = data()?.data ?? []
    if (showHidden()) return raw
    return raw.filter((e) => !e.name.startsWith("."))
  })

  const activePath = () => data()?.path || props.path || "/"

  const activeUploadCount = createMemo(() => uploads.filter((u) => u.status === "uploading").length)

  const navigate = (next: string) => {
    setActionError("")
    setHistoryOpen(false)
    props.onPathChange(next)
  }

  const refresh = () => {
    setActionError("")
    void listing.refetch()
  }

  const handleUploadFiles = async (files: File[]) => {
    const h = props.host
    if (!h || files.length === 0) return
    setActionError("")
    setUploadsExpanded(true)
    const dir = activePath()

    for (const file of files) {
      const id = nextUploadId++
      const remotePath = joinRemotePath(dir, file.name)
      const record: UploadRecord = {
        id,
        filename: file.name,
        remotePath,
        size: file.size,
        loaded: 0,
        percent: 0,
        bytesPerSec: 0,
        status: "uploading",
        timestamp: Date.now(),
      }
      setUploads((prev) => [record, ...prev].slice(0, MAX_UPLOAD_HISTORY))

      const startedAt = performance.now()
      try {
        await props.transport.sftpUpload(h.id, dir, file, (progress) => {
          setUploads(
            (u) => u.id === id,
            {
              loaded: progress.loaded,
              percent: progress.percent,
              bytesPerSec: progress.bytesPerSec,
            },
          )
        })
        const elapsedSec = Math.max(0.05, (performance.now() - startedAt) / 1000)
        setUploads(
          (u) => u.id === id,
          {
            loaded: file.size,
            percent: 100,
            bytesPerSec: Math.round(file.size / elapsedSec),
            status: "done",
          },
        )
        props.onNotify("success", props.labels.sftpUploadDone(file.name))
      } catch (err) {
        const msg = errorMessage(err)
        setUploads(
          (u) => u.id === id,
          {
            status: "error",
            error: msg,
            bytesPerSec: 0,
          },
        )
        props.onNotify("error", props.labels.sftpUploadFailed(file.name, msg))
      }
    }
    await listing.refetch()
  }

  const performMkdir = async (name: string) => {
    const h = props.host
    if (!h) return
    setActionError("")
    try {
      await props.transport.sftpMkdir(h.id, joinRemotePath(activePath(), name))
      await listing.refetch()
    } catch (err) {
      setActionError(errorMessage(err))
    }
  }

  const performRename = async (entry: SSHSFTPEntry, nextName: string) => {
    const h = props.host
    if (!h || nextName === entry.name) return
    setActionError("")
    try {
      await props.transport.sftpRename(h.id, entry.path, joinRemotePath(activePath(), nextName))
      await listing.refetch()
    } catch (err) {
      setActionError(errorMessage(err))
    }
  }

  const performDelete = async (entry: SSHSFTPEntry) => {
    const h = props.host
    if (!h) return
    setActionError("")
    try {
      await props.transport.sftpDelete(h.id, entry.path)
      await listing.refetch()
    } catch (err) {
      setActionError(errorMessage(err))
    }
  }

  const openViewer = async (entry: SSHSFTPEntry) => {
    const h = props.host
    if (!h || entry.isDir) return
    setViewerPath(entry.path)
    setViewerLoading(true)
    setViewerTruncated(false)
    setActionError("")
    try {
      const res = await props.transport.sftpRead(h.id, entry.path)
      setViewerContent(res.content)
      setViewerTruncated(res.truncated)
    } catch (err) {
      setActionError(errorMessage(err))
      setViewerPath(undefined)
    } finally {
      setViewerLoading(false)
    }
  }

  const saveViewer = async (nextContent: string) => {
    const h = props.host
    const target = viewerPath()
    if (!h || !target) return
    setViewerSaving(true)
    setActionError("")
    try {
      await props.transport.sftpWrite(h.id, target, nextContent)
      setViewerContent(nextContent)
      props.onNotify("success", props.labels.savedToast(target.split("/").pop() || target))
      await listing.refetch()
    } catch (err) {
      const msg = errorMessage(err)
      setActionError(msg)
      props.onNotify("error", msg)
    } finally {
      setViewerSaving(false)
    }
  }

  const triggerDownload = (entry: SSHSFTPEntry) => {
    const h = props.host
    if (!h || entry.isDir) return
    const url = props.transport.sftpDownloadURL(h.id, entry.path)
    const a = document.createElement("a")
    a.href = url
    a.download = entry.name
    document.body.appendChild(a)
    a.click()
    a.remove()
  }

  const contextMenuItems = createMemo<ContextMenuEntry[]>(() => {
    const m = menu()
    if (!m) return []
    const l = props.labels
    const entry = m.entry
    if (!entry) {
      return [
        { kind: "item", icon: IconFolderPlus, label: l.sftpNewFolder, onSelect: () => setMkdirOpen(true) },
        { kind: "item", icon: IconUpload, label: l.sftpUpload, onSelect: () => fileInput?.click() },
        { kind: "separator" },
        { kind: "item", icon: IconCopy, label: l.sftpCopyPath, onSelect: () => props.onCopy(activePath()) },
        { kind: "item", icon: IconRefreshCw, label: l.refresh, onSelect: () => refresh() },
      ]
    }
    const items: ContextMenuEntry[] = []
    if (entry.isDir) {
      items.push({ kind: "item", icon: IconFolder, label: entry.name, onSelect: () => navigate(entry.path) })
    } else {
      items.push({ kind: "item", icon: IconFileText, label: l.sftpEditFile, onSelect: () => void openViewer(entry) })
      items.push({ kind: "item", icon: IconDownload, label: l.sftpDownload, onSelect: () => triggerDownload(entry) })
    }
    items.push(
      { kind: "separator" },
      { kind: "item", icon: IconCopy, label: l.sftpCopyPath, onSelect: () => props.onCopy(entry.path) },
      { kind: "item", icon: IconPencil, label: l.sftpRename, onSelect: () => setRenamingEntry(entry) },
      { kind: "separator" },
      { kind: "item", icon: IconTrash2, label: l.delete, danger: true, onSelect: () => setDeletingEntry(entry) },
    )
    return items
  })

  return (
    <Show
      when={props.host}
      fallback={
        <div class="flex min-h-0 flex-1 flex-col items-center justify-center px-4 text-center text-xs text-v2-text-text-muted">
          {props.labels.sftpSelectHost}
        </div>
      }
    >
      <div
        class="relative flex min-h-0 flex-1 flex-col"
        onDragOver={(e) => {
          e.preventDefault()
          setDragging(true)
        }}
        onDragLeave={(e) => {
          if (e.currentTarget === e.target) setDragging(false)
        }}
        onDrop={(e) => {
          e.preventDefault()
          setDragging(false)
          const files = Array.from(e.dataTransfer?.files ?? [])
          void handleUploadFiles(files)
        }}
      >
        <Show when={dragging()}>
          <div
            class="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded border-2 border-dashed backdrop-blur-[1px]"
            style={{
              "border-color": "var(--ssh-info)",
              "background-color": "var(--ssh-info-soft)",
            }}
          >
            <div
              class="flex items-center gap-2 rounded bg-v2-background-bg-base px-3 py-2 text-xs font-medium shadow"
              style={{ color: "var(--ssh-info)" }}
            >
              <IconUpload class="size-4" />
              {props.labels.sftpDropHint}
            </div>
          </div>
        </Show>

        {/* Action toolbar */}
        <div class="flex flex-wrap items-center gap-1 border-b border-border-weak-base px-2 py-1.5">
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong disabled:opacity-40"
            title={props.labels.sftpUp}
            disabled={!data()?.parent}
            onClick={() => {
              const p = data()?.parent
              if (p) navigate(p)
            }}
          >
            <IconArrowUp class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            title={props.labels.sftpHome}
            onClick={() => navigate(data()?.home || "~")}
          >
            <IconHome class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            title={props.labels.refresh}
            onClick={() => refresh()}
          >
            <IconRefreshCw class={`size-3.5 ${listing.isFetching ? "animate-spin" : ""}`} />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            classList={{ "bg-surface-base-active text-v2-text-text-strong": showHidden() }}
            title={props.labels.sftpShowHidden}
            onClick={() => setShowHidden((v) => !v)}
          >
            <Show when={showHidden()} fallback={<IconEyeOff class="size-3.5" />}>
              <IconEye class="size-3.5" />
            </Show>
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            title={props.labels.sftpNewFolder}
            onClick={() => setMkdirOpen(true)}
          >
            <IconFolderPlus class="size-3.5" />
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded border border-border-weak-base px-1.5 py-0.5 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
            title={props.labels.sftpUpload}
            onClick={() => fileInput?.click()}
          >
            <IconUpload class="size-3" />
            <span>{props.labels.sftpUpload}</span>
          </button>
          <input
            ref={fileInput}
            type="file"
            multiple
            class="hidden"
            onChange={(e) => {
              const list = Array.from(e.currentTarget.files ?? [])
              e.currentTarget.value = ""
              void handleUploadFiles(list)
            }}
          />

          <label class="ml-auto flex items-center gap-1 text-[10px] text-v2-text-text-muted cursor-pointer">
            <input type="checkbox" checked={props.followCwd} onChange={() => props.onToggleFollowCwd()} />
            <span>{props.labels.sftpFollowCwd}</span>
          </label>
        </div>

        {/* Single Path Combobox (editable input + history dropdown, no breadcrumbs below) */}
        <div ref={pathBoxRef} class="relative border-b border-border-weak-base px-2 py-1.5">
          <form
            class="flex items-center rounded border border-border-weak-base bg-v2-background-bg-deep focus-within:border-border-strong-base"
            onSubmit={(e) => {
              e.preventDefault()
              const target = pathInput().trim()
              if (target) navigate(target)
            }}
          >
            <input
              type="text"
              class="min-w-0 flex-1 bg-transparent px-2 py-1 font-mono text-[11px] text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:outline-none"
              placeholder={props.labels.sftpPathPlaceholder}
              value={pathInput()}
              onInput={(e) => setPathInput(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" && !historyOpen()) setHistoryOpen(true)
                else if (e.key === "Escape") setHistoryOpen(false)
              }}
            />
            <button
              type="button"
              class="shrink-0 px-1.5 py-1 text-v2-text-text-muted hover:text-v2-text-text-strong"
              title={props.labels.sftpPathHistory}
              onClick={() => setHistoryOpen((v) => !v)}
            >
              <IconChevronDown class={`size-3.5 transition-transform ${historyOpen() ? "rotate-180" : ""}`} />
            </button>
          </form>

          <Show when={historyOpen()}>
            <div class="absolute inset-x-2 top-[calc(100%-2px)] z-30 max-h-56 overflow-y-auto rounded-md border border-border-weak-base bg-v2-background-bg-base py-1 shadow-xl">
              <Show
                when={pathHistory().length > 0}
                fallback={
                  <div class="px-2.5 py-2 text-center text-[11px] text-v2-text-text-muted">
                    {props.labels.sftpNoPathHistory}
                  </div>
                }
              >
                <For each={pathHistory()}>
                  {(histPath) => (
                    <button
                      type="button"
                      class="flex w-full items-center gap-1.5 px-2.5 py-1 text-left font-mono text-[11px] transition-colors"
                      classList={{
                        "bg-surface-base-active text-v2-text-text-strong font-medium": histPath === activePath(),
                        "text-v2-text-text-base hover:bg-surface-base-hover": histPath !== activePath(),
                      }}
                      onClick={() => navigate(histPath)}
                    >
                      <IconClock class="size-3 shrink-0 text-v2-text-text-muted" />
                      <span class="truncate">{histPath}</span>
                    </button>
                  )}
                </For>
              </Show>
            </div>
          </Show>
        </div>

        <Show when={actionError() || listing.error}>
          <div
            class="border-b px-2.5 py-1.5 text-[11px] break-all"
            style={{
              "border-color": "var(--ssh-danger-border)",
              "background-color": "var(--ssh-danger-soft)",
              color: "var(--ssh-danger)",
            }}
          >
            {actionError() || errorMessage(listing.error)}
          </div>
        </Show>

        {/* Full MobaXterm-style SFTP file table */}
        <div
          class="min-h-0 flex-1 overflow-auto"
          onContextMenu={(e) => {
            e.preventDefault()
            setMenu({ x: e.clientX, y: e.clientY })
          }}
        >
          <table class="w-full min-w-[540px] border-collapse text-left text-[11px]">
            <thead class="sticky top-0 z-10 border-b border-border-weak-base bg-v2-background-bg-base text-[10px] uppercase tracking-wide text-v2-text-text-muted">
              <tr>
                <th class="px-2 py-1.5 font-medium">{props.labels.sftpColName}</th>
                <th class="px-2 py-1.5 text-right font-medium">{props.labels.sftpColSize}</th>
                <th class="px-2 py-1.5 font-medium">{props.labels.sftpColModified}</th>
                <th class="px-2 py-1.5 font-medium">{props.labels.sftpColPermissions}</th>
                <th class="px-2 py-1.5 font-medium">{props.labels.sftpColOwner}</th>
                <th class="px-2 py-1.5 font-medium">{props.labels.sftpColGroup}</th>
                <th class="px-2 py-1.5 text-right font-medium" />
              </tr>
            </thead>
            <tbody class="divide-y divide-border-weak-base/50">
              <Show when={data()?.parent}>
                {(parentPath) => (
                  <tr
                    class="cursor-pointer text-v2-text-text-muted select-none"
                    classList={{
                      "bg-surface-base-active": selectedPath() === "..",
                      "hover:bg-surface-base-hover": selectedPath() !== "..",
                    }}
                    onClick={() => setSelectedPath("..")}
                    onDblClick={() => navigate(parentPath())}
                  >
                    <td class="px-2 py-1 font-medium" colSpan={7}>
                      <span class="inline-flex items-center gap-1.5">
                        <IconFolder class="size-3.5" style={{ color: "var(--ssh-file-folder)" }} />
                        ..
                      </span>
                    </td>
                  </tr>
                )}
              </Show>

              <Show
                when={!listing.isPending}
                fallback={
                  <tr>
                    <td class="px-2 py-6 text-center text-v2-text-text-muted" colSpan={7}>
                      <IconLoader2 class="mx-auto size-4 animate-spin" />
                    </td>
                  </tr>
                }
              >
                <Show
                  when={entries().length > 0}
                  fallback={
                    <tr>
                      <td class="px-2 py-6 text-center text-v2-text-text-muted" colSpan={7}>
                        {props.labels.sftpEmptyDir}
                      </td>
                    </tr>
                  }
                >
                  <For each={entries()}>
                    {(entry) => {
                      const isSel = () => selectedPath() === entry.path
                      const visual = getFileVisual(entry.name, entry.isDir, entry.isSymlink)
                      const FileIcon = visual.icon
                      return (
                        <tr
                          class="group cursor-pointer text-v2-text-text-base select-none"
                          classList={{
                            "bg-surface-base-active": isSel(),
                            "hover:bg-surface-base-hover": !isSel(),
                          }}
                          onClick={() => setSelectedPath(entry.path)}
                          onDblClick={() => {
                            if (entry.isDir) navigate(entry.path)
                            else void openViewer(entry)
                          }}
                          onContextMenu={(e) => {
                            e.preventDefault()
                            e.stopPropagation()
                            setSelectedPath(entry.path)
                            setMenu({ x: e.clientX, y: e.clientY, entry })
                          }}
                        >
                          <td class="max-w-[180px] truncate px-2 py-1 text-v2-text-text-strong" title={entry.path}>
                            <span class="inline-flex items-center gap-1.5">
                              <FileIcon class="size-3.5 shrink-0" style={{ color: visual.color }} />
                              <span class="truncate">{entry.name}</span>
                            </span>
                          </td>
                          <td class="whitespace-nowrap px-2 py-1 text-right font-mono text-v2-text-text-muted">
                            {entry.isDir ? "-" : formatBytes(entry.size)}
                          </td>
                          <td class="whitespace-nowrap px-2 py-1 font-mono text-v2-text-text-muted">
                            {formatDateTime(entry.modTime)}
                          </td>
                          <td class="whitespace-nowrap px-2 py-1 font-mono text-v2-text-text-muted">{entry.mode}</td>
                          <td class="whitespace-nowrap px-2 py-1 text-v2-text-text-muted">{entry.owner}</td>
                          <td class="whitespace-nowrap px-2 py-1 text-v2-text-text-muted">{entry.group}</td>
                          <td class="whitespace-nowrap px-2 py-1 text-right" onClick={(e) => e.stopPropagation()}>
                            <div
                              class="inline-flex items-center gap-0.5 transition-opacity"
                              classList={{
                                "opacity-100": isSel(),
                                "opacity-0 group-hover:opacity-100": !isSel(),
                              }}
                            >
                              <Show when={!entry.isDir}>
                                <button
                                  type="button"
                                  class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
                                  title={props.labels.sftpDownload}
                                  onClick={() => triggerDownload(entry)}
                                >
                                  <IconDownload class="size-3" />
                                </button>
                              </Show>
                              <button
                                type="button"
                                class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
                                title={props.labels.moreActions}
                                onClick={(e) => {
                                  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
                                  setMenu({ x: rect.right, y: rect.bottom + 4, entry })
                                }}
                              >
                                <IconMoreVertical class="size-3" />
                              </button>
                            </div>
                          </td>
                        </tr>
                      )
                    }}
                  </For>
                </Show>
              </Show>
            </tbody>
          </table>
        </div>

        {/* Upload Progress, Speed & History Drawer */}
        <Show when={uploads.length > 0}>
          <div class="shrink-0 border-t border-border-weak-base bg-v2-background-bg-deep text-[11px]">
            <div class="flex items-center justify-between px-2.5 py-1">
              <button
                type="button"
                class="inline-flex items-center gap-1.5 font-medium text-v2-text-text-strong hover:opacity-80"
                onClick={() => setUploadsExpanded((v) => !v)}
              >
                <IconUpload
                  class={`size-3 ${activeUploadCount() > 0 ? "animate-pulse" : ""}`}
                  style={{ color: activeUploadCount() > 0 ? "var(--ssh-info)" : "var(--text-weak)" }}
                />
                <span>
                  {props.labels.sftpUploadHistory} ({uploads.length})
                </span>
                <Show when={activeUploadCount() > 0}>
                  <span
                    class="rounded px-1.5 py-0 text-[10px] font-medium"
                    style={{
                      "background-color": "var(--ssh-info-soft)",
                      color: "var(--ssh-info)",
                    }}
                  >
                    {activeUploadCount()}
                  </span>
                </Show>
                <Show when={uploadsExpanded()} fallback={<IconChevronUp class="size-3 text-v2-text-text-muted" />}>
                  <IconChevronDown class="size-3 text-v2-text-text-muted" />
                </Show>
              </button>
              <Show when={activeUploadCount() === 0}>
                <button
                  type="button"
                  class="text-[10px] text-v2-text-text-muted hover:text-v2-text-text-strong"
                  onClick={() => setUploads([])}
                >
                  {props.labels.sftpClearHistory}
                </button>
              </Show>
            </div>

            <Show when={uploadsExpanded()}>
              <div class="max-h-40 divide-y divide-border-weak-base/50 overflow-y-auto border-t border-border-weak-base/70">
                <For each={uploads}>
                  {(u) => (
                    <div class="px-2.5 py-1.5 space-y-1">
                      <div class="flex items-center justify-between gap-2">
                        <span class="flex min-w-0 flex-1 items-center gap-1.5" title={u.remotePath}>
                          <Show when={u.status === "uploading"}>
                            <IconLoader2 class="size-3 shrink-0 animate-spin" style={{ color: "var(--ssh-info)" }} />
                          </Show>
                          <Show when={u.status === "done"}>
                            <IconCheckCircle2 class="size-3 shrink-0" style={{ color: "var(--ssh-success)" }} />
                          </Show>
                          <Show when={u.status === "error"}>
                            <IconXCircle class="size-3 shrink-0" style={{ color: "var(--ssh-danger)" }} />
                          </Show>
                          <span class="truncate font-medium text-v2-text-text-strong">{u.filename}</span>
                        </span>
                        <span class="shrink-0 font-mono text-[10px] text-v2-text-text-muted">
                          <Show when={u.status === "uploading"}>
                            <span style={{ color: "var(--ssh-info)" }}>{formatBytesPerSec(u.bytesPerSec)}</span> · {u.percent}%
                          </Show>
                          <Show when={u.status === "done"}>
                            {formatBytes(u.size)}
                            <Show when={u.bytesPerSec > 0}> · {formatBytesPerSec(u.bytesPerSec)}</Show>
                          </Show>
                          <Show when={u.status === "error"}>
                            <span style={{ color: "var(--ssh-danger)" }}>{u.error || "Error"}</span>
                          </Show>
                        </span>
                      </div>

                      <Show when={u.status === "uploading"}>
                        <div class="flex items-center gap-2">
                          <div
                            class="h-1.5 flex-1 overflow-hidden rounded-full"
                            style={{ "background-color": "var(--ssh-track)" }}
                          >
                            <div
                              class="h-full rounded-full transition-all duration-150"
                              style={{ width: `${u.percent}%`, "background-color": "var(--ssh-info)" }}
                            />
                          </div>
                          <span class="shrink-0 font-mono text-[9px] text-v2-text-text-muted">
                            {formatBytes(u.loaded)} / {formatBytes(u.size)}
                          </span>
                        </div>
                      </Show>
                    </div>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>

        {/* Context menu (Portal-anchored to exact cursor coordinates) */}
        <Show when={menu()}>
          {(m) => <ContextMenu x={m().x} y={m().y} items={contextMenuItems()} onClose={() => setMenu(undefined)} />}
        </Show>

        {/* New remote folder modal */}
        <Show when={mkdirOpen()}>
          <PromptDialog
            title={props.labels.sftpNewFolder}
            label={props.labels.sftpNewFolderPrompt}
            confirmLabel={props.labels.ok}
            cancelLabel={props.labels.cancel}
            onConfirm={performMkdir}
            onClose={() => setMkdirOpen(false)}
          />
        </Show>

        {/* Rename remote item modal */}
        <Show when={renamingEntry()}>
          {(entry) => (
            <PromptDialog
              title={props.labels.sftpRename}
              label={props.labels.renamePrompt}
              initialValue={entry().name}
              confirmLabel={props.labels.ok}
              cancelLabel={props.labels.cancel}
              onConfirm={(nextName) => performRename(entry(), nextName)}
              onClose={() => setRenamingEntry(undefined)}
            />
          )}
        </Show>

        {/* Delete remote item confirmation modal */}
        <Show when={deletingEntry()}>
          {(entry) => (
            <ConfirmDialog
              title={props.labels.sftpDeleteTitle}
              message={props.labels.sftpConfirmDelete(entry().name)}
              confirmLabel={props.labels.delete}
              cancelLabel={props.labels.cancel}
              danger
              onConfirm={() => performDelete(entry())}
              onClose={() => setDeletingEntry(undefined)}
            />
          )}
        </Show>

        {/* Syntax-highlighted, virtualized SFTP file viewer & editor */}
        <Show when={viewerPath()}>
          {(pathStr) => (
            <FileViewerModal
              path={pathStr()}
              content={viewerContent()}
              truncated={viewerTruncated()}
              loading={viewerLoading()}
              saving={viewerSaving()}
              labels={props.labels}
              highlightCode={props.highlightCode}
              onCopy={(text) => props.onCopy(text, pathStr().split("/").pop() || pathStr())}
              onSave={saveViewer}
              onClose={() => setViewerPath(undefined)}
            />
          )}
        </Show>
      </div>
    </Show>
  )
}
