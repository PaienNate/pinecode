import { createMemo, createSignal, For, Show } from "solid-js"
import { createStore } from "solid-js/store"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronRight from "~icons/lucide/chevron-right"
import IconCopy from "~icons/lucide/copy"
import IconDownload from "~icons/lucide/download"
import IconFolder from "~icons/lucide/folder"
import IconFolderOpen from "~icons/lucide/folder-open"
import IconFolderPlus from "~icons/lucide/folder-plus"
import IconHardDrive from "~icons/lucide/hard-drive"
import IconMoreVertical from "~icons/lucide/more-vertical"
import IconPencil from "~icons/lucide/pencil"
import IconPlus from "~icons/lucide/plus"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconSearch from "~icons/lucide/search"
import IconServer from "~icons/lucide/server"
import IconTerminal from "~icons/lucide/terminal"
import IconTrash2 from "~icons/lucide/trash-2"
import IconX from "~icons/lucide/x"
import { ContextMenu, type ContextMenuEntry } from "./context-menu"
import { type SSHLabels } from "./labels"
import { type SSHFolder, type SSHHost } from "./types"

type SessionsTreeProps = {
  folders: SSHFolder[]
  hosts: SSHHost[]
  activeHostId?: string
  openHostIds: Set<string>
  loading?: boolean
  importing?: boolean
  labels: SSHLabels
  onConnect: (host: SSHHost, forceNewTab?: boolean) => void
  onBrowseSFTP: (host: SSHHost) => void
  onCreateHost: (folderId?: string) => void
  onEditHost: (host: SSHHost) => void
  onDuplicateHost: (host: SSHHost) => void
  onCopyAddress: (host: SSHHost) => void
  onDeleteHost: (host: SSHHost) => void
  onMoveHost: (host: SSHHost, targetFolderId: string) => void
  onCreateFolder: (parentId?: string) => void
  onRenameFolder: (folder: SSHFolder) => void
  onDeleteFolder: (folder: SSHFolder) => void
  onImportConfig: () => void
  onRefresh: () => void
}

type MenuTarget =
  | { kind: "empty" }
  | { kind: "folder"; folder: SSHFolder }
  | { kind: "host"; host: SSHHost }

type MenuState = MenuTarget & { x: number; y: number }

const aiPolicyBadge = (policy: SSHHost["aiPolicy"]) => {
  switch (policy) {
    case "readonly":
      return {
        text: "RO",
        style: {
          "background-color": "var(--ssh-info-soft)",
          color: "var(--ssh-info)",
          "border-color": "var(--ssh-info-border)",
        },
      }
    case "allow-all":
      return {
        text: "ALL",
        style: {
          "background-color": "var(--ssh-warning-soft)",
          color: "var(--ssh-warning)",
          "border-color": "var(--ssh-warning-border)",
        },
      }
    case "deny":
      return {
        text: "OFF",
        style: {
          "background-color": "var(--ssh-danger-soft)",
          color: "var(--ssh-danger)",
          "border-color": "var(--ssh-danger-border)",
        },
      }
    default:
      return {
        text: "ASK",
        style: {
          "background-color": "var(--ssh-success-soft)",
          color: "var(--ssh-success)",
          "border-color": "var(--ssh-success-border)",
        },
      }
  }
}

export function SessionsTree(props: SessionsTreeProps) {
  const [query, setQuery] = createSignal("")
  const [selectedHostId, setSelectedHostId] = createSignal<string>("")
  const [dragOverFolderId, setDragOverFolderId] = createSignal<string | undefined>(undefined)
  const [menu, setMenu] = createSignal<MenuState | undefined>(undefined)
  const [collapsed, setCollapsed] = createStore<Record<string, boolean>>({})

  const normalizedQuery = createMemo(() => query().trim().toLowerCase())

  const filteredHosts = createMemo(() => {
    const q = normalizedQuery()
    if (!q) return props.hosts
    return props.hosts.filter(
      (h) =>
        h.name.toLowerCase().includes(q) ||
        h.host.toLowerCase().includes(q) ||
        h.username.toLowerCase().includes(q) ||
        h.note.toLowerCase().includes(q),
    )
  })

  const foldersByParent = createMemo(() => {
    const map = new Map<string, SSHFolder[]>()
    for (const f of props.folders) {
      const pid = f.parentId || ""
      const list = map.get(pid)
      if (list) list.push(f)
      else map.set(pid, [f])
    }
    return map
  })

  const hostsByFolder = createMemo(() => {
    const map = new Map<string, SSHHost[]>()
    const folderIds = new Set(props.folders.map((f) => f.id))
    for (const h of filteredHosts()) {
      const fid = h.folderId && folderIds.has(h.folderId) ? h.folderId : ""
      const list = map.get(fid)
      if (list) list.push(h)
      else map.set(fid, [h])
    }
    return map
  })

  const countInSubtree = (folderId: string): number => {
    let count = hostsByFolder().get(folderId)?.length ?? 0
    for (const child of foldersByParent().get(folderId) ?? []) {
      count += countInSubtree(child.id)
    }
    return count
  }

  const toggleFolder = (id: string) => {
    setCollapsed(id, (prev) => !prev)
  }

  const handleDropHost = (e: DragEvent, targetFolderId: string) => {
    e.preventDefault()
    e.stopPropagation()
    setDragOverFolderId(undefined)
    const hostId = e.dataTransfer?.getData("application/x-pinecode-ssh-host")
    if (!hostId) return
    const host = props.hosts.find((h) => h.id === hostId)
    if (!host || host.folderId === targetFolderId) return
    props.onMoveHost(host, targetFolderId)
  }

  const openMenuAtButton = (e: MouseEvent, next: MenuTarget) => {
    e.stopPropagation()
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    setMenu({ ...next, x: rect.right, y: rect.bottom + 4 })
  }

  const menuItems = createMemo<ContextMenuEntry[]>(() => {
    const m = menu()
    if (!m) return []
    const l = props.labels
    if (m.kind === "empty") {
      return [
        { kind: "item", icon: IconPlus, label: l.newHost, onSelect: () => props.onCreateHost("") },
        { kind: "item", icon: IconFolderPlus, label: l.newFolder, onSelect: () => props.onCreateFolder("") },
        { kind: "separator" },
        { kind: "item", icon: IconDownload, label: l.importSSHConfig, onSelect: () => props.onImportConfig() },
        { kind: "item", icon: IconRefreshCw, label: l.refresh, onSelect: () => props.onRefresh() },
      ]
    }
    if (m.kind === "folder") {
      const folder = m.folder
      return [
        { kind: "item", icon: IconPlus, label: l.newHost, onSelect: () => props.onCreateHost(folder.id) },
        { kind: "item", icon: IconFolderPlus, label: l.newSubfolder, onSelect: () => props.onCreateFolder(folder.id) },
        { kind: "separator" },
        { kind: "item", icon: IconPencil, label: l.renameFolderTitle, onSelect: () => props.onRenameFolder(folder) },
        { kind: "item", icon: IconTrash2, label: l.delete, danger: true, onSelect: () => props.onDeleteFolder(folder) },
      ]
    }
    const host = m.host
    return [
      { kind: "item", icon: IconTerminal, label: l.connect, onSelect: () => props.onConnect(host, false) },
      { kind: "item", icon: IconPlus, label: l.openNewTab, onSelect: () => props.onConnect(host, true) },
      { kind: "item", icon: IconHardDrive, label: l.browseSFTP, onSelect: () => props.onBrowseSFTP(host) },
      { kind: "separator" },
      { kind: "item", icon: IconPencil, label: l.edit, onSelect: () => props.onEditHost(host) },
      { kind: "item", icon: IconCopy, label: l.copyAddress, onSelect: () => props.onCopyAddress(host) },
      { kind: "item", icon: IconCopy, label: l.duplicate, onSelect: () => props.onDuplicateHost(host) },
      { kind: "separator" },
      { kind: "item", icon: IconTrash2, label: l.delete, danger: true, onSelect: () => props.onDeleteHost(host) },
    ]
  })

  const renderHostRow = (host: SSHHost, depth: number) => {
    const badge = aiPolicyBadge(host.aiPolicy)
    const isActive = () => props.activeHostId === host.id
    const isSelected = () => selectedHostId() === host.id
    const isOpen = () => props.openHostIds.has(host.id)

    return (
      <div
        role="button"
        tabIndex={0}
        draggable={true}
        class="group flex items-center gap-1.5 rounded-md px-1.5 py-1.5 text-xs transition-colors cursor-pointer select-none"
        classList={{
          "bg-surface-base-active text-v2-text-text-strong": isActive() || isSelected(),
          "hover:bg-surface-base-hover text-v2-text-text-base": !isActive() && !isSelected(),
        }}
        style={{ "padding-left": `${depth * 14 + 8}px` }}
        title={
          host.note
            ? `${host.username}@${host.host}:${host.port} — ${host.note}\n${props.labels.doubleClickHint}`
            : `${host.username}@${host.host}:${host.port}\n${props.labels.doubleClickHint}`
        }
        onDragStart={(e) => {
          e.dataTransfer?.setData("application/x-pinecode-ssh-host", host.id)
          if (e.dataTransfer) e.dataTransfer.effectAllowed = "move"
        }}
        onClick={() => setSelectedHostId(host.id)}
        onDblClick={() => {
          setSelectedHostId(host.id)
          props.onConnect(host, true)
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault()
            props.onConnect(host, true)
          }
        }}
        onContextMenu={(e) => {
          e.preventDefault()
          e.stopPropagation()
          setSelectedHostId(host.id)
          setMenu({ kind: "host", x: e.clientX, y: e.clientY, host })
        }}
      >
        <span class="relative flex shrink-0 items-center justify-center">
          <IconServer
            class="size-3.5"
            style={{ color: host.connected || isOpen() ? "var(--ssh-info)" : "var(--text-weak)" }}
          />
          <span
            class="absolute -bottom-0.5 -right-0.5 size-1.5 rounded-full border border-v2-background-bg-base"
            style={{
              "background-color": host.connected || isOpen() ? "var(--ssh-success)" : "var(--ssh-idle-dot)",
            }}
          />
        </span>

        <div class="min-w-0 flex-1">
          <div class="flex items-center gap-1.5">
            <span class="truncate font-medium">{host.name}</span>
            <Show when={host.proxyType !== "none"}>
              <span class="shrink-0 rounded border border-border-weak-base px-1 py-0 text-[9px] uppercase text-v2-text-text-muted">
                {host.proxyType}
              </span>
            </Show>
            <span
              class="shrink-0 rounded border px-1 py-0 text-[9px] font-medium"
              style={badge.style}
            >
              {badge.text}
            </span>
          </div>
          <div class="truncate text-[10px] text-v2-text-text-muted">
            {host.username}@{host.host}:{host.port}
            <Show when={host.note}>
              <span class="ml-1 opacity-75">· {host.note}</span>
            </Show>
          </div>
        </div>

        {/* Quick actions: always visible when selected, revealed on hover, plus explicit menu button */}
        <div
          class="flex shrink-0 items-center gap-0.5 transition-opacity"
          classList={{
            "opacity-100": isSelected() || isActive(),
            "opacity-0 group-hover:opacity-100": !isSelected() && !isActive(),
          }}
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
            title={props.labels.connect}
            onClick={() => props.onConnect(host, false)}
          >
            <IconTerminal class="size-3" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
            title={props.labels.browseSFTP}
            onClick={() => props.onBrowseSFTP(host)}
          >
            <IconHardDrive class="size-3" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
            title={props.labels.moreActions}
            onClick={(e) => openMenuAtButton(e, { kind: "host", host })}
          >
            <IconMoreVertical class="size-3" />
          </button>
        </div>
      </div>
    )
  }

  const renderFolder = (folder: SSHFolder, depth: number) => {
    const isCollapsed = () => !normalizedQuery() && Boolean(collapsed[folder.id])
    const childFolders = () => foldersByParent().get(folder.id) ?? []
    const childHosts = () => hostsByFolder().get(folder.id) ?? []
    const total = () => countInSubtree(folder.id)
    const isDragTarget = () => dragOverFolderId() === folder.id

    return (
      <Show when={!normalizedQuery() || total() > 0}>
        <div
          class="rounded-md transition-colors"
          style={
            isDragTarget()
              ? {
                  "background-color": "var(--ssh-info-soft)",
                  outline: "1px solid var(--ssh-info-border)",
                }
              : undefined
          }
          onDragOver={(e) => {
            e.preventDefault()
            e.stopPropagation()
            setDragOverFolderId(folder.id)
          }}
          onDragLeave={(e) => {
            if (e.currentTarget === e.target) setDragOverFolderId(undefined)
          }}
          onDrop={(e) => handleDropHost(e, folder.id)}
        >
          <div
            class="group flex items-center gap-1 rounded-md px-1.5 py-1.5 text-xs text-v2-text-text-base hover:bg-surface-base-hover cursor-pointer select-none"
            style={{ "padding-left": `${depth * 14 + 4}px` }}
            onClick={() => toggleFolder(folder.id)}
            onContextMenu={(e) => {
              e.preventDefault()
              e.stopPropagation()
              setMenu({ kind: "folder", x: e.clientX, y: e.clientY, folder })
            }}
          >
            <span class="shrink-0 text-v2-text-text-muted">
              <Show when={isCollapsed()} fallback={<IconChevronDown class="size-3.5" />}>
                <IconChevronRight class="size-3.5" />
              </Show>
            </span>
            <span class="shrink-0" style={{ color: "var(--ssh-file-folder)" }}>
              <Show when={isCollapsed()} fallback={<IconFolderOpen class="size-3.5" />}>
                <IconFolder class="size-3.5" />
              </Show>
            </span>
            <span class="min-w-0 flex-1 truncate font-medium">{folder.name}</span>
            <span class="shrink-0 text-[10px] text-v2-text-text-muted">{total()}</span>
            <button
              type="button"
              class="shrink-0 rounded p-0.5 text-v2-text-text-muted opacity-0 transition-opacity hover:bg-surface-base-active hover:text-v2-text-text-strong group-hover:opacity-100"
              title={props.labels.moreActions}
              onClick={(e) => openMenuAtButton(e, { kind: "folder", folder })}
            >
              <IconMoreVertical class="size-3" />
            </button>
          </div>
          <Show when={!isCollapsed()}>
            <For each={childFolders()}>{(sub) => renderFolder(sub, depth + 1)}</For>
            <For each={childHosts()}>{(host) => renderHostRow(host, depth + 1)}</For>
          </Show>
        </div>
      </Show>
    )
  }

  return (
    <div class="flex min-h-0 flex-1 flex-col">
      {/* Header bar with clear New Host / New Folder / Import / Refresh actions (mobaxtauri style) */}
      <div class="flex items-center justify-between gap-1 border-b border-border-weak-base px-2.5 py-1.5">
        <span class="text-[11px] font-semibold uppercase tracking-wider text-v2-text-text-muted">
          {props.labels.sessions}
        </span>
        <div class="flex items-center gap-0.5">
          <button
            type="button"
            class="rounded p-1 hover:bg-surface-base-hover"
            style={{ color: "var(--ssh-info)" }}
            title={props.labels.newHost}
            onClick={() => props.onCreateHost("")}
          >
            <IconPlus class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            title={props.labels.newFolder}
            onClick={() => props.onCreateFolder("")}
          >
            <IconFolderPlus class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong disabled:opacity-40"
            title={props.labels.importSSHConfig}
            disabled={props.importing}
            onClick={() => props.onImportConfig()}
          >
            <IconDownload class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            title={props.labels.refresh}
            onClick={() => props.onRefresh()}
          >
            <IconRefreshCw class={`size-3.5 ${props.loading ? "animate-spin" : ""}`} />
          </button>
        </div>
      </div>

      {/* Search bar */}
      <div class="border-b border-border-weak-base px-2 py-1.5">
        <div class="relative flex items-center">
          <IconSearch class="pointer-events-none absolute left-2 size-3.5 text-v2-text-text-muted" />
          <input
            type="text"
            class="w-full rounded border border-border-weak-base bg-v2-background-bg-deep py-1 pl-7 pr-6 text-xs text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:border-border-strong-base focus:outline-none"
            placeholder={props.labels.searchHosts}
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
          />
          <Show when={query()}>
            <button
              type="button"
              class="absolute right-1.5 rounded p-0.5 text-v2-text-text-muted hover:text-v2-text-text-strong"
              onClick={() => setQuery("")}
            >
              <IconX class="size-3" />
            </button>
          </Show>
        </div>
      </div>

      {/* Tree list (supports right-click on empty area + drop-to-root) */}
      <div
        class="min-h-0 flex-1 overflow-y-auto px-1.5 py-1.5 space-y-0.5"
        onContextMenu={(e) => {
          e.preventDefault()
          setMenu({ kind: "empty", x: e.clientX, y: e.clientY })
        }}
        onDragOver={(e) => {
          e.preventDefault()
          setDragOverFolderId("")
        }}
        onDrop={(e) => handleDropHost(e, "")}
      >
        <Show
          when={props.hosts.length > 0 || props.folders.length > 0}
          fallback={
            <div class="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center">
              <IconServer class="size-8 text-v2-text-text-muted opacity-50" />
              <div class="text-xs font-medium text-v2-text-text-strong">{props.labels.noHosts}</div>
              <div class="text-[11px] text-v2-text-text-muted">{props.labels.noHostsHint}</div>
              <div class="mt-2 flex flex-wrap justify-center gap-1.5">
                <button
                  type="button"
                  class="rounded bg-surface-base-active px-2.5 py-1 text-xs font-medium text-v2-text-text-strong hover:bg-surface-base-hover"
                  onClick={() => props.onCreateHost("")}
                >
                  {props.labels.newHost}
                </button>
                <button
                  type="button"
                  class="rounded border border-border-weak-base px-2.5 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
                  disabled={props.importing}
                  onClick={() => props.onImportConfig()}
                >
                  {props.importing ? props.labels.importing : props.labels.importSSHConfig}
                </button>
              </div>
            </div>
          }
        >
          <For each={foldersByParent().get("") ?? []}>{(folder) => renderFolder(folder, 0)}</For>
          <For each={hostsByFolder().get("") ?? []}>{(host) => renderHostRow(host, 0)}</For>
        </Show>
      </div>

      {/* Subtle MobaXterm usage hint */}
      <div class="border-t border-border-weak-base px-2.5 py-1 text-[10px] text-v2-text-text-muted truncate">
        {props.labels.doubleClickHint}
      </div>

      <Show when={menu()}>
        {(m) => <ContextMenu x={m().x} y={m().y} items={menuItems()} onClose={() => setMenu(undefined)} />}
      </Show>
    </div>
  )
}
