import { useQuery } from "@tanstack/solid-query"
import { createEffect, createMemo, createSignal, For, Show } from "solid-js"
import IconArrowUp from "~icons/lucide/arrow-up"
import IconCopy from "~icons/lucide/copy"
import IconDownload from "~icons/lucide/download"
import IconEye from "~icons/lucide/eye"
import IconEyeOff from "~icons/lucide/eye-off"
import IconFileText from "~icons/lucide/file-text"
import IconFolder from "~icons/lucide/folder"
import IconFolderPlus from "~icons/lucide/folder-plus"
import IconHome from "~icons/lucide/home"
import IconLink from "~icons/lucide/link"
import IconLoader2 from "~icons/lucide/loader-2"
import IconMoreVertical from "~icons/lucide/more-vertical"
import IconPencil from "~icons/lucide/pencil"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconSave from "~icons/lucide/save"
import IconTrash2 from "~icons/lucide/trash-2"
import IconUpload from "~icons/lucide/upload"
import IconX from "~icons/lucide/x"
import { ContextMenu, type ContextMenuEntry } from "./context-menu"
import { errorMessage, formatBytes, formatDateTime, joinRemotePath } from "./format"
import { type SSHLabels } from "./labels"
import { ConfirmDialog, PromptDialog } from "./prompt-dialog"
import { type SSHHost, type SSHSFTPEntry, type SSHTransport } from "./types"

type SFTPPanelProps = {
  transport: SSHTransport
  host?: SSHHost
  path: string
  followCwd: boolean
  labels: SSHLabels
  onPathChange: (nextPath: string) => void
  onToggleFollowCwd: () => void
}

function copyTextFallback(text: string): void {
  if (typeof navigator !== "undefined" && navigator.clipboard && window.isSecureContext) {
    void navigator.clipboard.writeText(text).catch(() => {})
    return
  }
  const ta = document.createElement("textarea")
  ta.value = text
  ta.style.position = "fixed"
  ta.style.opacity = "0"
  document.body.appendChild(ta)
  ta.select()
  try {
    document.execCommand("copy")
  } catch {
    // ignore fallback failure
  }
  ta.remove()
}

export function SFTPPanel(props: SFTPPanelProps) {
  const [pathInput, setPathInput] = createSignal("")
  const [showHidden, setShowHidden] = createSignal(false)
  const [dragging, setDragging] = createSignal(false)
  const [selectedPath, setSelectedPath] = createSignal("")
  const [uploadProgress, setUploadProgress] = createSignal<number | undefined>(undefined)
  const [actionError, setActionError] = createSignal("")

  // Context menu & in-app dialogs (no window.prompt / window.confirm)
  const [menu, setMenu] = createSignal<{ x: number; y: number; entry?: SSHSFTPEntry } | undefined>(undefined)
  const [mkdirOpen, setMkdirOpen] = createSignal(false)
  const [renamingEntry, setRenamingEntry] = createSignal<SSHSFTPEntry | undefined>(undefined)
  const [deletingEntry, setDeletingEntry] = createSignal<SSHSFTPEntry | undefined>(undefined)

  // Quick text file editor modal state
  const [editingPath, setEditingPath] = createSignal<string | undefined>(undefined)
  const [editContent, setEditContent] = createSignal("")
  const [editTruncated, setEditTruncated] = createSignal(false)
  const [editLoading, setEditLoading] = createSignal(false)
  const [editSaving, setEditSaving] = createSignal(false)

  let fileInput: HTMLInputElement | undefined

  const listing = useQuery(() => ({
    queryKey: ["ssh", props.transport.scopeKey, "sftp", props.host?.id ?? "", props.path] as const,
    queryFn: () => props.transport.sftpList(props.host!.id, props.path),
    enabled: Boolean(props.host?.id),
    retry: false,
  }))

  const data = () => (listing.isPending ? undefined : listing.data)

  createEffect(() => {
    const resolved = data()?.path
    if (resolved !== undefined) {
      setPathInput(resolved)
    } else if (props.path) {
      setPathInput(props.path)
    }
  })

  const entries = createMemo(() => {
    const raw = data()?.data ?? []
    if (showHidden()) return raw
    return raw.filter((e) => !e.name.startsWith("."))
  })

  const activePath = () => data()?.path || props.path || "/"

  const breadcrumbs = createMemo(() => {
    const p = activePath()
    if (!p || p === "/") return [{ label: "/", path: "/" }]
    const parts = p.split("/").filter(Boolean)
    const out = [{ label: "/", path: "/" }]
    let acc = ""
    for (const part of parts) {
      acc += `/${part}`
      out.push({ label: part, path: acc })
    }
    return out
  })

  const navigate = (next: string) => {
    setActionError("")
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
    setUploadProgress(0)
    try {
      await props.transport.sftpUpload(h.id, activePath(), files, (pct) => setUploadProgress(pct))
      await listing.refetch()
    } catch (err) {
      setActionError(errorMessage(err))
    } finally {
      setUploadProgress(undefined)
    }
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

  const openEditor = async (entry: SSHSFTPEntry) => {
    const h = props.host
    if (!h || entry.isDir) return
    setEditingPath(entry.path)
    setEditLoading(true)
    setEditTruncated(false)
    setActionError("")
    try {
      const res = await props.transport.sftpRead(h.id, entry.path)
      setEditContent(res.content)
      setEditTruncated(res.truncated)
    } catch (err) {
      setActionError(errorMessage(err))
      setEditingPath(undefined)
    } finally {
      setEditLoading(false)
    }
  }

  const saveEditor = async () => {
    const h = props.host
    const target = editingPath()
    if (!h || !target) return
    setEditSaving(true)
    setActionError("")
    try {
      await props.transport.sftpWrite(h.id, target, editContent())
      setEditingPath(undefined)
      await listing.refetch()
    } catch (err) {
      setActionError(errorMessage(err))
    } finally {
      setEditSaving(false)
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
        { kind: "item", icon: IconCopy, label: l.sftpCopyPath, onSelect: () => copyTextFallback(activePath()) },
        { kind: "item", icon: IconRefreshCw, label: l.refresh, onSelect: () => refresh() },
      ]
    }
    const items: ContextMenuEntry[] = []
    if (entry.isDir) {
      items.push({ kind: "item", icon: IconFolder, label: entry.name, onSelect: () => navigate(entry.path) })
    } else {
      items.push({ kind: "item", icon: IconFileText, label: l.sftpEditFile, onSelect: () => void openEditor(entry) })
      items.push({ kind: "item", icon: IconDownload, label: l.sftpDownload, onSelect: () => triggerDownload(entry) })
    }
    items.push(
      { kind: "separator" },
      { kind: "item", icon: IconCopy, label: l.sftpCopyPath, onSelect: () => copyTextFallback(entry.path) },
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
          <div class="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded border-2 border-dashed border-sky-400 bg-sky-500/15 backdrop-blur-[1px]">
            <div class="flex items-center gap-2 rounded bg-v2-background-bg-base px-3 py-2 text-xs font-medium text-sky-300 shadow">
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

        {/* Path jump input + clickable breadcrumbs */}
        <form
          class="border-b border-border-weak-base px-2 py-1"
          onSubmit={(e) => {
            e.preventDefault()
            const target = pathInput().trim()
            if (target) navigate(target)
          }}
        >
          <input
            type="text"
            class="w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2 py-1 font-mono text-[11px] text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:border-border-strong-base focus:outline-none"
            placeholder={props.labels.sftpPathPlaceholder}
            value={pathInput()}
            onInput={(e) => setPathInput(e.currentTarget.value)}
          />
          <div class="mt-1 flex flex-wrap items-center gap-0.5 text-[10px] text-v2-text-text-muted">
            <For each={breadcrumbs()}>
              {(crumb, idx) => (
                <>
                  <Show when={idx() > 0}>
                    <span class="opacity-50">/</span>
                  </Show>
                  <button
                    type="button"
                    class="rounded px-1 py-0.5 hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                    onClick={() => navigate(crumb.path)}
                  >
                    {crumb.label}
                  </button>
                </>
              )}
            </For>
          </div>
        </form>

        <Show when={uploadProgress() !== undefined}>
          <div class="border-b border-border-weak-base bg-sky-500/10 px-2.5 py-1 text-[11px] text-sky-300">
            <div>{props.labels.sftpUploading(uploadProgress() ?? 0)}</div>
            <div class="mt-1 h-1 w-full overflow-hidden rounded-full bg-surface-base-hover">
              <div class="h-full bg-sky-400 transition-all" style={{ width: `${uploadProgress() ?? 0}%` }} />
            </div>
          </div>
        </Show>

        <Show when={actionError() || listing.error}>
          <div class="border-b border-rose-500/30 bg-rose-500/10 px-2.5 py-1.5 text-[11px] text-rose-400 break-all">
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
                    class="cursor-pointer text-v2-text-text-muted hover:bg-surface-base-hover"
                    onDblClick={() => navigate(parentPath())}
                    onClick={() => navigate(parentPath())}
                  >
                    <td class="px-2 py-1 font-medium" colSpan={7}>
                      <span class="inline-flex items-center gap-1.5">
                        <IconFolder class="size-3.5 text-amber-400/80" />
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
                      return (
                        <tr
                          class="group cursor-pointer text-v2-text-text-base"
                          classList={{
                            "bg-surface-base-active": isSel(),
                            "hover:bg-surface-base-hover": !isSel(),
                          }}
                          onClick={() => setSelectedPath(entry.path)}
                          onDblClick={() => {
                            if (entry.isDir) navigate(entry.path)
                            else void openEditor(entry)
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
                              <Show
                                when={entry.isDir}
                                fallback={
                                  <Show
                                    when={entry.isSymlink}
                                    fallback={<IconFileText class="size-3.5 shrink-0 text-v2-text-text-muted" />}
                                  >
                                    <IconLink class="size-3.5 shrink-0 text-sky-400" />
                                  </Show>
                                }
                              >
                                <IconFolder class="size-3.5 shrink-0 text-amber-400/85" />
                              </Show>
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

        {/* Context menu */}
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

        {/* Built-in remote text file editor modal */}
        <Show when={editingPath()}>
          {(pathStr) => (
            <div
              class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
              onClick={(e) => {
                if (e.target === e.currentTarget) setEditingPath(undefined)
              }}
            >
              <div class="flex h-[80vh] w-full max-w-3xl flex-col overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl">
                <div class="flex items-center justify-between border-b border-border-weak-base px-4 py-2.5">
                  <div class="min-w-0 flex-1 truncate font-mono text-xs text-v2-text-text-strong">{pathStr()}</div>
                  <button
                    type="button"
                    class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                    onClick={() => setEditingPath(undefined)}
                  >
                    <IconX class="size-4" />
                  </button>
                </div>

                <Show when={editTruncated()}>
                  <div class="border-b border-amber-500/30 bg-amber-500/10 px-4 py-1.5 text-xs text-amber-300">
                    {props.labels.sftpTruncatedNotice}
                  </div>
                </Show>

                <Show
                  when={!editLoading()}
                  fallback={
                    <div class="flex flex-1 items-center justify-center">
                      <IconLoader2 class="size-5 animate-spin text-v2-text-text-muted" />
                    </div>
                  }
                >
                  <textarea
                    class="min-h-0 flex-1 resize-none bg-v2-background-bg-deep p-3 font-mono text-xs leading-relaxed text-v2-text-text-strong focus:outline-none"
                    value={editContent()}
                    onInput={(e) => setEditContent(e.currentTarget.value)}
                  />
                </Show>

                <div class="flex items-center justify-end gap-2 border-t border-border-weak-base px-4 py-2.5">
                  <button
                    type="button"
                    class="rounded border border-border-weak-base px-3 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
                    onClick={() => setEditingPath(undefined)}
                  >
                    {props.labels.cancel}
                  </button>
                  <button
                    type="button"
                    class="inline-flex items-center gap-1.5 rounded bg-sky-600 px-3 py-1 text-xs font-medium text-white hover:bg-sky-500 disabled:opacity-50"
                    disabled={editLoading() || editSaving() || editTruncated()}
                    onClick={() => void saveEditor()}
                  >
                    <Show when={editSaving()} fallback={<IconSave class="size-3.5" />}>
                      <IconLoader2 class="size-3.5 animate-spin" />
                    </Show>
                    {editSaving() ? props.labels.saving : props.labels.save}
                  </button>
                </div>
              </div>
            </div>
          )}
        </Show>
      </div>
    </Show>
  )
}
