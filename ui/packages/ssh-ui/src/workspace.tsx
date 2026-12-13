import { useQuery, useQueryClient } from "@tanstack/solid-query"
import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import { createStore } from "solid-js/store"
import IconFolderTree from "~icons/lucide/folder-tree"
import IconHardDrive from "~icons/lucide/hard-drive"
import IconLoader2 from "~icons/lucide/loader-2"
import IconPlus from "~icons/lucide/plus"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconSearch from "~icons/lucide/search"
import IconServer from "~icons/lucide/server"
import IconTerminal from "~icons/lucide/terminal"
import IconX from "~icons/lucide/x"
import { errorMessage } from "./format"
import { HostDialog } from "./host-dialog"
import { defaultSSHLabels, type SSHLabels } from "./labels"
import { MonitorBar } from "./monitor-bar"
import { ConfirmDialog, PromptDialog } from "./prompt-dialog"
import { SessionsTree } from "./sessions-tree"
import { SFTPPanel } from "./sftp-panel"
import { SSHTerminal, type SSHTerminalHandle } from "./ssh-terminal"
import { SSHToastHost, type SSHToastItem, type SSHToastKind } from "./toast"
import {
  type SSHFolder,
  type SSHHighlightFn,
  type SSHHost,
  type SSHHostUpsert,
  type SSHMetrics,
  type SSHShell,
  type SSHTransport,
} from "./types"

type SSHWorkspaceProps = {
  transport: SSHTransport
  labels?: Partial<SSHLabels>
  /** Optional syntax highlighter for the SFTP file viewer. */
  highlightCode?: SSHHighlightFn
}

type SidebarTab = "sessions" | "sftp"

type FolderPromptState =
  | { kind: "create"; parentId: string }
  | { kind: "rename"; folder: SSHFolder }

type DeleteConfirmState =
  | { kind: "host"; host: SSHHost }
  | { kind: "folder"; folder: SSHFolder }

function writeClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard
      .writeText(text)
      .then(() => true)
      .catch(() => fallbackExecCopy(text))
  }
  return Promise.resolve(fallbackExecCopy(text))
}

function fallbackExecCopy(text: string): boolean {
  const ta = document.createElement("textarea")
  ta.value = text
  ta.style.position = "fixed"
  ta.style.opacity = "0"
  document.body.appendChild(ta)
  ta.select()
  let ok: boolean
  try {
    ok = document.execCommand("copy")
  } catch {
    ok = false
  }
  ta.remove()
  return ok
}

export function SSHWorkspace(props: SSHWorkspaceProps) {
  const queryClient = useQueryClient()
  const labels = createMemo<SSHLabels>(() => ({ ...defaultSSHLabels, ...props.labels }))

  const [sidebarTab, setSidebarTab] = createSignal<SidebarTab>("sessions")
  const [sidebarWidth, setSidebarWidth] = createSignal(300)
  const [activeTabId, setActiveTabId] = createSignal<string>("")
  const [sftpHostId, setSftpHostId] = createSignal<string>("")
  const [followCwd, setFollowCwd] = createSignal(true)
  const [monitorEnabled, setMonitorEnabled] = createSignal(true)
  const [monitorExpanded, setMonitorExpanded] = createSignal(false)

  const [sftpPaths, setSftpPaths] = createStore<Record<string, string>>({})
  const [metricsByShell, setMetricsByShell] = createStore<Record<string, SSHMetrics>>({})
  const [cpuHistoryByShell, setCpuHistoryByShell] = createStore<Record<string, number[]>>({})
  const [exitedShells, setExitedShells] = createStore<Record<string, boolean>>({})

  // Toast feedback stack
  const [toasts, setToasts] = createSignal<SSHToastItem[]>([])
  let nextToastId = 1
  const pushToast = (kind: SSHToastKind, text: string) => {
    const id = nextToastId++
    setToasts((prev) => [...prev.slice(-3), { id, kind, text }])
    setTimeout(() => {
      setToasts((prev) => prev.filter((item) => item.id !== id))
    }, 2600)
  }

  const copyWithToast = (text: string, displayLabel?: string) => {
    void writeClipboard(text).then((ok) => {
      const preview = displayLabel || (text.length > 60 ? `${text.slice(0, 60)}...` : text)
      if (ok) pushToast("success", labels().copiedToast(preview))
      else pushToast("error", "Clipboard unavailable")
    })
  }

  // Modals
  const [dialogOpen, setDialogOpen] = createSignal(false)
  const [editingHost, setEditingHost] = createSignal<SSHHost | undefined>(undefined)
  const [duplicatingHost, setDuplicatingHost] = createSignal<SSHHost | undefined>(undefined)
  const [defaultFolderId, setDefaultFolderId] = createSignal<string>("")
  const [folderPrompt, setFolderPrompt] = createSignal<FolderPromptState | undefined>(undefined)
  const [deleteConfirm, setDeleteConfirm] = createSignal<DeleteConfirmState | undefined>(undefined)

  const [connectingHostId, setConnectingHostId] = createSignal<string>("")
  const [importing, setImporting] = createSignal(false)

  const termHandles = new Map<string, SSHTerminalHandle>()

  const foldersQuery = useQuery(() => ({
    queryKey: ["ssh", props.transport.scopeKey, "folders"] as const,
    queryFn: () => props.transport.listFolders(),
    retry: false,
  }))

  const hostsQuery = useQuery(() => ({
    queryKey: ["ssh", props.transport.scopeKey, "hosts"] as const,
    queryFn: () => props.transport.listHosts(),
    retry: false,
  }))

  const shellsQuery = useQuery(() => ({
    queryKey: ["ssh", props.transport.scopeKey, "shells"] as const,
    queryFn: () => props.transport.listShells(),
    retry: false,
  }))

  const folders = () => (foldersQuery.isPending ? [] : (foldersQuery.data ?? []))
  const hosts = () => (hostsQuery.isPending ? [] : (hostsQuery.data ?? []))
  const shells = () => (shellsQuery.isPending ? [] : (shellsQuery.data ?? []))

  const openHostIds = createMemo(() => new Set(shells().map((s) => s.hostId)))

  createEffect(() => {
    const list = shells()
    const current = activeTabId()
    if (list.length === 0) {
      if (current) setActiveTabId("")
      return
    }
    if (!current || !list.some((s) => s.id === current)) {
      setActiveTabId(list[0].id)
    }
  })

  const activeShell = createMemo<SSHShell | undefined>(() => shells().find((s) => s.id === activeTabId()))

  createEffect(() => {
    const sh = activeShell()
    if (sh?.hostId) {
      setSftpHostId(sh.hostId)
    }
  })

  const activeSFTPHost = createMemo<SSHHost | undefined>(() => {
    const id = sftpHostId() || activeShell()?.hostId
    return id ? hosts().find((h) => h.id === id) : undefined
  })

  const activeSFTPKey = () => activeShell()?.id || activeSFTPHost()?.id || ""
  const activeSFTPPath = () => sftpPaths[activeSFTPKey()] ?? ""

  const invalidateAll = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "folders"] }),
      queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] }),
      queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "shells"] }),
    ])
  }

  const openShellForHost = async (host: SSHHost, forceNewTab = false) => {
    if (!forceNewTab) {
      const existing = shells().find((s) => s.hostId === host.id && s.status === "running" && !exitedShells[s.id])
      if (existing) {
        setActiveTabId(existing.id)
        setSftpHostId(host.id)
        return
      }
    }
    setConnectingHostId(host.id)
    try {
      const created = await props.transport.createShell({ hostId: host.id, cols: 120, rows: 32 })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "shells"] }),
        queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] }),
      ])
      setActiveTabId(created.id)
      setSftpHostId(host.id)
    } catch (err) {
      pushToast("error", `${host.name}: ${errorMessage(err)}`)
    } finally {
      setConnectingHostId("")
    }
  }

  const closeShellTab = async (shell: SSHShell) => {
    try {
      await props.transport.deleteShell(shell.id)
      termHandles.delete(shell.id)
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "shells"] })
      const remaining = shells().filter((s) => s.id !== shell.id)
      if (activeTabId() === shell.id) {
        setActiveTabId(remaining[0]?.id ?? "")
      }
    } catch (err) {
      pushToast("error", errorMessage(err))
    }
  }

  const handleSaveHost = async (hostId: string | undefined, input: SSHHostUpsert, connectAfter: boolean) => {
    let saved: SSHHost
    if (hostId) {
      saved = await props.transport.updateHost(hostId, input)
    } else {
      saved = await props.transport.createHost(input)
    }
    await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] })
    pushToast("success", labels().savedToast(saved.name))
    if (connectAfter) {
      void openShellForHost(saved, true)
    }
  }

  const handleMoveHost = async (host: SSHHost, targetFolderId: string) => {
    try {
      await props.transport.updateHost(host.id, {
        folderId: targetFolderId,
        name: host.name,
        host: host.host,
        port: host.port,
        username: host.username,
        authType: host.authType,
        proxyType: host.proxyType,
        proxyHost: host.proxyHost,
        proxyPort: host.proxyPort,
        proxyUser: host.proxyUser,
        jumpHostId: host.jumpHostId,
        note: host.note,
        aiPolicy: host.aiPolicy,
      })
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] })
    } catch (err) {
      pushToast("error", errorMessage(err))
    }
  }

  const performDeleteHost = async (host: SSHHost) => {
    try {
      await props.transport.deleteHost(host.id)
      await invalidateAll()
    } catch (err) {
      pushToast("error", errorMessage(err))
    }
  }

  const performDeleteFolder = async (folder: SSHFolder) => {
    try {
      await props.transport.deleteFolder(folder.id)
      await invalidateAll()
    } catch (err) {
      pushToast("error", errorMessage(err))
    }
  }

  const handleFolderPromptConfirm = async (name: string) => {
    const state = folderPrompt()
    if (!state) return
    try {
      if (state.kind === "create") {
        await props.transport.createFolder({ name, parentId: state.parentId })
      } else {
        await props.transport.updateFolder(state.folder.id, {
          name,
          parentId: state.folder.parentId,
          sortOrder: state.folder.sortOrder,
        })
      }
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "folders"] })
    } catch (err) {
      pushToast("error", errorMessage(err))
    }
  }

  const handleImportConfig = async () => {
    setImporting(true)
    try {
      const imported = await props.transport.importLocalConfig()
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] })
      pushToast("success", labels().importedCount(imported.length))
    } catch (err) {
      pushToast("error", errorMessage(err))
    } finally {
      setImporting(false)
    }
  }

  // Drag splitter for resizable MobaXterm left sidebar (delta-based so PineCode's outer sidebar offset never causes jumps)
  let workspaceEl: HTMLDivElement | undefined
  let draggingSplitter = false
  let dragStartX = 0
  let dragStartWidth = 300
  let prevUserSelect = ""

  const onPointerMove = (e: PointerEvent) => {
    if (!draggingSplitter) return
    const delta = e.clientX - dragStartX
    const containerW = workspaceEl?.clientWidth ?? 1200
    const maxWidth = Math.max(360, Math.min(840, containerW - 280))
    const next = Math.round(Math.min(maxWidth, Math.max(220, dragStartWidth + delta)))
    setSidebarWidth(next)
  }
  const onPointerUp = () => {
    if (!draggingSplitter) return
    draggingSplitter = false
    document.body.style.cursor = ""
    document.body.style.userSelect = prevUserSelect
  }
  window.addEventListener("pointermove", onPointerMove)
  window.addEventListener("pointerup", onPointerUp)
  window.addEventListener("pointercancel", onPointerUp)
  window.addEventListener("blur", onPointerUp)
  onCleanup(() => {
    window.removeEventListener("pointermove", onPointerMove)
    window.removeEventListener("pointerup", onPointerUp)
    window.removeEventListener("pointercancel", onPointerUp)
    window.removeEventListener("blur", onPointerUp)
  })

  return (
    <div ref={workspaceEl} class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div class="flex min-h-0 flex-1 overflow-hidden">
        {/* Left Sidebar: Sessions / SFTP dual tabs */}
        <aside
          class="flex min-h-0 shrink-0 flex-col border-r border-border-weak-base bg-v2-background-bg-base"
          style={{ width: `${sidebarWidth()}px` }}
        >
          <div class="flex items-center gap-1 border-b border-border-weak-base bg-v2-background-bg-deep p-1 text-xs">
            <button
              type="button"
              class="flex flex-1 items-center justify-center gap-1.5 rounded px-2 py-1 transition-colors"
              classList={{
                "bg-v2-background-bg-base text-v2-text-text-strong font-medium shadow-xs": sidebarTab() === "sessions",
                "text-v2-text-text-muted hover:text-v2-text-text-base": sidebarTab() !== "sessions",
              }}
              onClick={() => setSidebarTab("sessions")}
            >
              <IconFolderTree class="size-3.5" />
              <span>{labels().sessions}</span>
            </button>
            <button
              type="button"
              class="flex flex-1 items-center justify-center gap-1.5 rounded px-2 py-1 transition-colors"
              classList={{
                "bg-v2-background-bg-base text-v2-text-text-strong font-medium shadow-xs": sidebarTab() === "sftp",
                "text-v2-text-text-muted hover:text-v2-text-text-base": sidebarTab() !== "sftp",
              }}
              onClick={() => setSidebarTab("sftp")}
            >
              <IconHardDrive class="size-3.5" />
              <span class="truncate">
                {labels().sftp}
                <Show when={activeSFTPHost()}>
                  {(h) => <span class="ml-1 text-[10px] opacity-70">({h().name})</span>}
                </Show>
              </span>
            </button>
          </div>

          <Show when={sidebarTab() === "sessions"}>
            <SessionsTree
              folders={folders()}
              hosts={hosts()}
              activeHostId={activeShell()?.hostId || sftpHostId()}
              openHostIds={openHostIds()}
              loading={hostsQuery.isFetching || foldersQuery.isFetching}
              importing={importing()}
              labels={labels()}
              onConnect={(h, forceNew) => void openShellForHost(h, forceNew)}
              onBrowseSFTP={(h) => {
                setSftpHostId(h.id)
                setSidebarTab("sftp")
              }}
              onCreateHost={(fid) => {
                setEditingHost(undefined)
                setDuplicatingHost(undefined)
                setDefaultFolderId(fid || "")
                setDialogOpen(true)
              }}
              onEditHost={(h) => {
                setEditingHost(h)
                setDuplicatingHost(undefined)
                setDefaultFolderId(h.folderId)
                setDialogOpen(true)
              }}
              onDuplicateHost={(h) => {
                setEditingHost(undefined)
                setDuplicatingHost(h)
                setDefaultFolderId(h.folderId)
                setDialogOpen(true)
              }}
              onCopyAddress={(h) => copyWithToast(`${h.username}@${h.host}:${h.port}`)}
              onDeleteHost={(h) => setDeleteConfirm({ kind: "host", host: h })}
              onMoveHost={(h, fid) => void handleMoveHost(h, fid)}
              onCreateFolder={(pid) => setFolderPrompt({ kind: "create", parentId: pid || "" })}
              onRenameFolder={(f) => setFolderPrompt({ kind: "rename", folder: f })}
              onDeleteFolder={(f) => setDeleteConfirm({ kind: "folder", folder: f })}
              onImportConfig={() => void handleImportConfig()}
              onRefresh={() => void invalidateAll()}
            />
          </Show>

          <Show when={sidebarTab() === "sftp"}>
            <SFTPPanel
              transport={props.transport}
              host={activeSFTPHost()}
              path={activeSFTPPath()}
              followCwd={followCwd()}
              labels={labels()}
              highlightCode={props.highlightCode}
              onNotify={pushToast}
              onCopy={copyWithToast}
              onPathChange={(next) => {
                const key = activeSFTPKey()
                if (key) setSftpPaths(key, next)
              }}
              onToggleFollowCwd={() => setFollowCwd((v) => !v)}
            />
          </Show>
        </aside>

        {/* Resizable splitter */}
        <div
          class="w-1.5 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-surface-interactive-weak"
          onPointerDown={(e) => {
            if (e.button !== 0) return
            e.preventDefault()
            draggingSplitter = true
            dragStartX = e.clientX
            dragStartWidth = sidebarWidth()
            prevUserSelect = document.body.style.userSelect
            document.body.style.userSelect = "none"
            document.body.style.cursor = "col-resize"
          }}
        />

        {/* Right Main Area: Multi-Tab Shell + Remote Monitor Bar */}
        <main class="flex min-h-0 min-w-0 flex-1 flex-col bg-v2-background-bg-deep">
          {/* Multi-tab strip */}
          <div class="flex items-center justify-between gap-2 border-b border-border-weak-base bg-v2-background-bg-base px-2 py-1">
            <div class="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
              <For each={shells()}>
                {(sh) => {
                  const isActive = () => activeTabId() === sh.id
                  const isExited = () => Boolean(exitedShells[sh.id]) || sh.status !== "running"
                  return (
                    <div
                      class="group flex max-w-[200px] shrink-0 cursor-pointer items-center gap-1.5 rounded border px-2.5 py-1 text-xs transition-colors"
                      classList={{
                        "border-border-strong-base bg-v2-background-bg-deep text-v2-text-text-strong font-medium": isActive(),
                        "border-transparent text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base":
                          !isActive(),
                      }}
                      onClick={() => setActiveTabId(sh.id)}
                    >
                      <span
                        class="size-2 shrink-0 rounded-full"
                        style={{
                          "background-color": isExited() ? "var(--ssh-warning)" : "var(--ssh-success)",
                        }}
                      />
                      <span class="truncate">{sh.title || sh.hostName}</span>
                      <button
                        type="button"
                        class="rounded p-0.5 opacity-60 hover:bg-surface-base-active hover:opacity-100"
                        onClick={(e) => {
                          e.stopPropagation()
                          void closeShellTab(sh)
                        }}
                      >
                        <IconX class="size-3" />
                      </button>
                    </div>
                  )
                }}
              </For>

              <Show when={activeShell()}>
                {(sh) => {
                  const host = () => hosts().find((h) => h.id === sh().hostId)
                  return (
                    <Show when={host()}>
                      {(h) => (
                        <button
                          type="button"
                          class="shrink-0 rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                          title={labels().newTabForHost}
                          onClick={() => void openShellForHost(h(), true)}
                        >
                          <IconPlus class="size-3.5" />
                        </button>
                      )}
                    </Show>
                  )
                }}
              </Show>
            </div>

            <Show when={activeShell()}>
              {(sh) => (
                <div class="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                    title={labels().searchTerminal}
                    onClick={() => termHandles.get(sh().id)?.toggleSearch()}
                  >
                    <IconSearch class="size-3.5" />
                  </button>
                  <button
                    type="button"
                    class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                    title={labels().reconnect}
                    onClick={() => termHandles.get(sh().id)?.reconnect()}
                  >
                    <IconRefreshCw class="size-3.5" />
                  </button>
                </div>
              )}
            </Show>
          </div>

          {/* Terminal stack / Empty state */}
          <div class="relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <Show when={connectingHostId()}>
              <div
                class="absolute inset-x-0 top-0 z-10 flex items-center justify-center gap-2 py-1.5 text-xs font-medium"
                style={{
                  "background-color": "var(--ssh-info-soft)",
                  color: "var(--ssh-info)",
                }}
              >
                <IconLoader2 class="size-3.5 animate-spin" />
                <span>{labels().connecting}</span>
              </div>
            </Show>

            <Show
              when={shells().length > 0}
              fallback={
                <div class="flex min-h-0 flex-1 flex-col items-center justify-center gap-4 overflow-y-auto p-6 text-center">
                  <div class="flex flex-col items-center gap-2">
                    <div class="flex size-12 items-center justify-center rounded-xl border border-border-weak-base bg-v2-background-bg-base">
                      <IconTerminal class="size-6 text-v2-text-text-muted" />
                    </div>
                    <h2 class="text-sm font-semibold text-v2-text-text-strong">{labels().noOpenTabs}</h2>
                    <p class="max-w-md text-xs text-v2-text-text-muted">{labels().noOpenTabsHint}</p>
                  </div>

                  <Show when={hosts().length > 0}>
                    <div class="w-full max-w-2xl">
                      <div class="mb-2 text-left text-[11px] font-medium uppercase tracking-wide text-v2-text-text-muted">
                        {labels().quickConnect}
                      </div>
                      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
                        <For each={hosts().slice(0, 9)}>
                          {(h) => (
                            <button
                              type="button"
                              class="flex items-center gap-2.5 rounded-lg border border-border-weak-base bg-v2-background-bg-base px-3 py-2 text-left transition-colors hover:border-border-strong-base hover:bg-surface-base-hover"
                              onClick={() => void openShellForHost(h, false)}
                            >
                              <IconServer class="size-4 shrink-0 text-v2-text-text-muted" />
                              <div class="min-w-0 flex-1">
                                <div class="truncate text-xs font-medium text-v2-text-text-strong">{h.name}</div>
                                <div class="truncate text-[10px] text-v2-text-text-muted">
                                  {h.username}@{h.host}:{h.port}
                                </div>
                              </div>
                            </button>
                          )}
                        </For>
                      </div>
                    </div>
                  </Show>
                </div>
              }
            >
              <For each={shells()}>
                {(sh) => {
                  const isActive = () => activeTabId() === sh.id
                  return (
                    <div class="min-h-0 flex-1 flex-col" classList={{ flex: isActive(), hidden: !isActive() }}>
                      <SSHTerminal
                        shellId={sh.id}
                        wsURL={props.transport.shellWSURL(sh.id)}
                        active={isActive()}
                        monitorEnabled={monitorEnabled()}
                        labels={labels()}
                        onCWD={(cwd) => {
                          if (followCwd()) setSftpPaths(sh.id, cwd)
                        }}
                        onMetrics={(m) => {
                          setMetricsByShell(sh.id, m)
                          setCpuHistoryByShell(sh.id, (prev) => [...(prev ?? []), m.cpuPercent].slice(-12))
                        }}
                        onExit={() => setExitedShells(sh.id, true)}
                        onRef={(handle) => termHandles.set(sh.id, handle)}
                      />
                    </div>
                  )
                }}
              </For>
            </Show>
          </div>

          {/* Bottom Collapsible Remote Monitoring Bar (with RTT + Top Processes) */}
          <Show when={activeShell()}>
            {(sh) => (
              <MonitorBar
                hostName={sh().hostName}
                metrics={metricsByShell[sh().id]}
                cpuHistory={cpuHistoryByShell[sh().id]}
                enabled={monitorEnabled()}
                expanded={monitorExpanded()}
                labels={labels()}
                onCopyCommand={(cmd) => copyWithToast(cmd)}
                onToggleExpanded={() => setMonitorExpanded((v) => !v)}
                onToggleEnabled={() => setMonitorEnabled((v) => !v)}
              />
            )}
          </Show>
        </main>
      </div>

      {/* Add / Edit / Duplicate SSH Host modal */}
      <Show when={dialogOpen()}>
        <HostDialog
          host={editingHost()}
          duplicateSource={duplicatingHost()}
          defaultFolderId={defaultFolderId()}
          folders={folders()}
          allHosts={hosts()}
          labels={labels()}
          onTest={(input) => props.transport.testHost(input)}
          onSave={handleSaveHost}
          onClose={() => setDialogOpen(false)}
        />
      </Show>

      {/* Folder Create / Rename modal */}
      <Show when={folderPrompt()}>
        {(fp) => (
          <PromptDialog
            title={fp().kind === "create" ? labels().newFolder : labels().renameFolderTitle}
            label={fp().kind === "create" ? labels().folderNamePrompt : labels().renamePrompt}
            initialValue={fp().kind === "rename" ? (fp() as { kind: "rename"; folder: SSHFolder }).folder.name : ""}
            confirmLabel={labels().ok}
            cancelLabel={labels().cancel}
            onConfirm={handleFolderPromptConfirm}
            onClose={() => setFolderPrompt(undefined)}
          />
        )}
      </Show>

      {/* Delete Host / Folder confirmation modal */}
      <Show when={deleteConfirm()}>
        {(dc) => (
          <ConfirmDialog
            title={dc().kind === "host" ? labels().deleteHostTitle : labels().deleteFolderTitle}
            message={
              dc().kind === "host"
                ? labels().confirmDeleteHost((dc() as { kind: "host"; host: SSHHost }).host.name)
                : labels().confirmDeleteFolder((dc() as { kind: "folder"; folder: SSHFolder }).folder.name)
            }
            confirmLabel={labels().delete}
            cancelLabel={labels().cancel}
            danger
            onConfirm={() =>
              dc().kind === "host"
                ? performDeleteHost((dc() as { kind: "host"; host: SSHHost }).host)
                : performDeleteFolder((dc() as { kind: "folder"; folder: SSHFolder }).folder)
            }
            onClose={() => setDeleteConfirm(undefined)}
          />
        )}
      </Show>

      {/* Portal Toast feedback */}
      <SSHToastHost items={toasts()} onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))} />
    </div>
  )
}
