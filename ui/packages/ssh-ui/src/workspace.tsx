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
import { SessionsTree } from "./sessions-tree"
import { SFTPPanel } from "./sftp-panel"
import { SSHTerminal, type SSHTerminalHandle } from "./ssh-terminal"
import { type SSHFolder, type SSHHost, type SSHHostUpsert, type SSHMetrics, type SSHShell, type SSHTransport } from "./types"

type SSHWorkspaceProps = {
  transport: SSHTransport
  labels?: Partial<SSHLabels>
}

type SidebarTab = "sessions" | "sftp"

export function SSHWorkspace(props: SSHWorkspaceProps) {
  const queryClient = useQueryClient()
  const labels = createMemo<SSHLabels>(() => ({ ...defaultSSHLabels, ...props.labels }))

  const [sidebarTab, setSidebarTab] = createSignal<SidebarTab>("sessions")
  const [sidebarWidth, setSidebarWidth] = createSignal(310)
  const [activeTabId, setActiveTabId] = createSignal<string>("")
  const [sftpHostId, setSftpHostId] = createSignal<string>("")
  const [followCwd, setFollowCwd] = createSignal(true)
  const [monitorEnabled, setMonitorEnabled] = createSignal(true)
  const [monitorExpanded, setMonitorExpanded] = createSignal(true)

  const [sftpPaths, setSftpPaths] = createStore<Record<string, string>>({})
  const [metricsByShell, setMetricsByShell] = createStore<Record<string, SSHMetrics>>({})
  const [exitedShells, setExitedShells] = createStore<Record<string, boolean>>({})

  const [dialogOpen, setDialogOpen] = createSignal(false)
  const [editingHost, setEditingHost] = createSignal<SSHHost | undefined>(undefined)
  const [defaultFolderId, setDefaultFolderId] = createSignal<string>("")
  const [connectingHostId, setConnectingHostId] = createSignal<string>("")
  const [importing, setImporting] = createSignal(false)
  const [notice, setNotice] = createSignal<{ kind: "info" | "error"; text: string } | undefined>(undefined)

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

  // Keep activeTabId valid whenever open shells change.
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

  // When switching active shell tab, follow its host in the SFTP sidebar.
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

  const showNotice = (kind: "info" | "error", text: string) => {
    setNotice({ kind, text })
  }

  const openShellForHost = async (host: SSHHost) => {
    setNotice(undefined)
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
      showNotice("error", `${host.name}: ${errorMessage(err)}`)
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
      showNotice("error", errorMessage(err))
    }
  }

  const handleSaveHost = async (hostId: string | undefined, input: SSHHostUpsert) => {
    if (hostId) {
      await props.transport.updateHost(hostId, input)
    } else {
      await props.transport.createHost(input)
    }
    await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] })
  }

  const handleDeleteHost = async (host: SSHHost) => {
    if (!window.confirm(labels().confirmDeleteHost(host.name))) return
    try {
      await props.transport.deleteHost(host.id)
      await invalidateAll()
    } catch (err) {
      showNotice("error", errorMessage(err))
    }
  }

  const handleCreateFolder = async (parentId?: string) => {
    const name = window.prompt(labels().folderNamePrompt)
    if (!name || !name.trim()) return
    try {
      await props.transport.createFolder({ name: name.trim(), parentId: parentId || "" })
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "folders"] })
    } catch (err) {
      showNotice("error", errorMessage(err))
    }
  }

  const handleRenameFolder = async (folder: SSHFolder) => {
    const next = window.prompt(labels().renamePrompt, folder.name)
    if (!next || !next.trim() || next.trim() === folder.name) return
    try {
      await props.transport.updateFolder(folder.id, { name: next.trim(), parentId: folder.parentId, sortOrder: folder.sortOrder })
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "folders"] })
    } catch (err) {
      showNotice("error", errorMessage(err))
    }
  }

  const handleDeleteFolder = async (folder: SSHFolder) => {
    if (!window.confirm(labels().confirmDeleteFolder(folder.name))) return
    try {
      await props.transport.deleteFolder(folder.id)
      await invalidateAll()
    } catch (err) {
      showNotice("error", errorMessage(err))
    }
  }

  const handleImportConfig = async () => {
    setImporting(true)
    setNotice(undefined)
    try {
      const imported = await props.transport.importLocalConfig()
      await queryClient.invalidateQueries({ queryKey: ["ssh", props.transport.scopeKey, "hosts"] })
      showNotice("info", labels().importedCount(imported.length))
    } catch (err) {
      showNotice("error", errorMessage(err))
    } finally {
      setImporting(false)
    }
  }

  // Drag splitter for resizable MobaXterm left sidebar.
  let draggingSplitter = false
  const onPointerMove = (e: MouseEvent) => {
    if (!draggingSplitter) return
    const next = Math.min(680, Math.max(220, e.clientX))
    setSidebarWidth(next)
  }
  const onPointerUp = () => {
    if (!draggingSplitter) return
    draggingSplitter = false
    document.body.style.cursor = ""
  }
  window.addEventListener("mousemove", onPointerMove)
  window.addEventListener("mouseup", onPointerUp)
  onCleanup(() => {
    window.removeEventListener("mousemove", onPointerMove)
    window.removeEventListener("mouseup", onPointerUp)
  })

  return (
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden">
      <Show when={notice()}>
        {(n) => (
          <div
            class="flex items-center justify-between border-b px-3 py-1.5 text-xs"
            classList={{
              "border-rose-500/30 bg-rose-500/10 text-rose-400": n().kind === "error",
              "border-emerald-500/30 bg-emerald-500/10 text-emerald-400": n().kind === "info",
            }}
          >
            <span class="min-w-0 flex-1 truncate">{n().text}</span>
            <button type="button" class="ml-2 rounded p-0.5 hover:bg-black/15" onClick={() => setNotice(undefined)}>
              <IconX class="size-3.5" />
            </button>
          </div>
        )}
      </Show>

      <div class="flex min-h-0 flex-1 overflow-hidden">
        {/* Left Sidebar: Sessions / SFTP dual tabs */}
        <aside
          class="flex min-h-0 shrink-0 flex-col border-r border-border-weak-base bg-v2-background-bg-base"
          style={{ width: `${sidebarWidth()}px` }}
        >
          {/* Segmented sidebar switcher */}
          <div class="flex items-center border-b border-border-weak-base bg-v2-background-bg-deep p-1 gap-1 text-xs">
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
              loading={hostsQuery.isFetching || foldersQuery.isFetching}
              importing={importing()}
              labels={labels()}
              onConnect={(h) => void openShellForHost(h)}
              onBrowseSFTP={(h) => {
                setSftpHostId(h.id)
                setSidebarTab("sftp")
              }}
              onCreateHost={(fid) => {
                setEditingHost(undefined)
                setDefaultFolderId(fid || "")
                setDialogOpen(true)
              }}
              onEditHost={(h) => {
                setEditingHost(h)
                setDefaultFolderId(h.folderId)
                setDialogOpen(true)
              }}
              onDeleteHost={(h) => void handleDeleteHost(h)}
              onCreateFolder={(pid) => void handleCreateFolder(pid)}
              onRenameFolder={(f) => void handleRenameFolder(f)}
              onDeleteFolder={(f) => void handleDeleteFolder(f)}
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
          class="w-1 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-sky-500/40"
          onMouseDown={() => {
            draggingSplitter = true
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
                        class="size-1.5 shrink-0 rounded-full"
                        classList={{
                          "bg-emerald-400": !isExited(),
                          "bg-amber-400": isExited(),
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
                          onClick={() => void openShellForHost(h())}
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
              <div class="absolute inset-x-0 top-0 z-10 flex items-center justify-center gap-2 bg-sky-500/15 py-1.5 text-xs text-sky-300">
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
                              onClick={() => void openShellForHost(h)}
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
                        onMetrics={(m) => setMetricsByShell(sh.id, m)}
                        onExit={() => setExitedShells(sh.id, true)}
                        onRef={(handle) => termHandles.set(sh.id, handle)}
                      />
                    </div>
                  )
                }}
              </For>
            </Show>
          </div>

          {/* Bottom Collapsible Remote Monitoring Bar */}
          <Show when={activeShell()}>
            {(sh) => (
              <MonitorBar
                hostName={sh().hostName}
                metrics={metricsByShell[sh().id]}
                enabled={monitorEnabled()}
                expanded={monitorExpanded()}
                labels={labels()}
                onToggleExpanded={() => setMonitorExpanded((v) => !v)}
                onToggleEnabled={() => setMonitorEnabled((v) => !v)}
              />
            )}
          </Show>
        </main>
      </div>

      {/* Add / Edit SSH Host modal */}
      <Show when={dialogOpen()}>
        <HostDialog
          host={editingHost()}
          defaultFolderId={defaultFolderId()}
          folders={folders()}
          allHosts={hosts()}
          labels={labels()}
          onTest={(input) => props.transport.testHost(input)}
          onSave={handleSaveHost}
          onClose={() => setDialogOpen(false)}
        />
      </Show>
    </div>
  )
}
