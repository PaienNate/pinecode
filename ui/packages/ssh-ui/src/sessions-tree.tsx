import { createMemo, createSignal, For, Show } from "solid-js"
import { createStore } from "solid-js/store"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronRight from "~icons/lucide/chevron-right"
import IconDownload from "~icons/lucide/download"
import IconFolder from "~icons/lucide/folder"
import IconFolderOpen from "~icons/lucide/folder-open"
import IconFolderPlus from "~icons/lucide/folder-plus"
import IconHardDrive from "~icons/lucide/hard-drive"
import IconPencil from "~icons/lucide/pencil"
import IconPlus from "~icons/lucide/plus"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconSearch from "~icons/lucide/search"
import IconServer from "~icons/lucide/server"
import IconTerminal from "~icons/lucide/terminal"
import IconTrash2 from "~icons/lucide/trash-2"
import { type SSHLabels } from "./labels"
import { type SSHFolder, type SSHHost } from "./types"

type SessionsTreeProps = {
  folders: SSHFolder[]
  hosts: SSHHost[]
  activeHostId?: string
  loading?: boolean
  importing?: boolean
  labels: SSHLabels
  onConnect: (host: SSHHost) => void
  onBrowseSFTP: (host: SSHHost) => void
  onCreateHost: (folderId?: string) => void
  onEditHost: (host: SSHHost) => void
  onDeleteHost: (host: SSHHost) => void
  onCreateFolder: (parentId?: string) => void
  onRenameFolder: (folder: SSHFolder) => void
  onDeleteFolder: (folder: SSHFolder) => void
  onImportConfig: () => void
  onRefresh: () => void
}

const aiPolicyBadge = (policy: SSHHost["aiPolicy"]) => {
  switch (policy) {
    case "readonly":
      return { text: "RO", cls: "bg-sky-500/15 text-sky-400 border-sky-500/30" }
    case "allow-all":
      return { text: "ALL", cls: "bg-amber-500/15 text-amber-400 border-amber-500/30" }
    case "deny":
      return { text: "OFF", cls: "bg-rose-500/15 text-rose-400 border-rose-500/30" }
    default:
      return { text: "ASK", cls: "bg-emerald-500/15 text-emerald-400 border-emerald-500/30" }
  }
}

export function SessionsTree(props: SessionsTreeProps) {
  const [query, setQuery] = createSignal("")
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

  const renderHostRow = (host: SSHHost, depth: number) => {
    const badge = aiPolicyBadge(host.aiPolicy)
    const isSelected = () => props.activeHostId === host.id
    return (
      <div
        class="group flex items-center gap-1.5 rounded px-1.5 py-1 text-xs transition-colors cursor-pointer"
        classList={{
          "bg-surface-base-active text-v2-text-text-strong": isSelected(),
          "hover:bg-surface-base-hover text-v2-text-text-base": !isSelected(),
        }}
        style={{ "padding-left": `${depth * 14 + 8}px` }}
        title={host.note ? `${host.username}@${host.host}:${host.port} — ${host.note}` : `${host.username}@${host.host}:${host.port}`}
        onDblClick={() => props.onConnect(host)}
        onClick={() => props.onConnect(host)}
      >
        <span class="relative flex shrink-0 items-center justify-center text-v2-text-text-muted">
          <IconServer class="size-3.5" />
          <span
            class="absolute -bottom-0.5 -right-0.5 size-1.5 rounded-full border border-v2-background-bg-base"
            classList={{
              "bg-emerald-400": host.connected,
              "bg-neutral-500/60": !host.connected,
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
            <span class={`shrink-0 rounded border px-1 py-0 text-[9px] font-medium ${badge.cls}`}>{badge.text}</span>
          </div>
          <div class="truncate text-[10px] text-v2-text-text-muted">
            {host.username}@{host.host}:{host.port}
            <Show when={host.note}>
              <span class="ml-1 opacity-75">· {host.note}</span>
            </Show>
          </div>
        </div>

        <div class="hidden shrink-0 items-center gap-0.5 group-hover:flex" onClick={(e) => e.stopPropagation()}>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
            title={props.labels.connect}
            onClick={() => props.onConnect(host)}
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
            title={props.labels.edit}
            onClick={() => props.onEditHost(host)}
          >
            <IconPencil class="size-3" />
          </button>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-rose-500/15 hover:text-rose-400"
            title={props.labels.delete}
            onClick={() => props.onDeleteHost(host)}
          >
            <IconTrash2 class="size-3" />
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

    return (
      <Show when={!normalizedQuery() || total() > 0}>
        <div>
          <div
            class="group flex items-center gap-1 rounded px-1.5 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover cursor-pointer select-none"
            style={{ "padding-left": `${depth * 14 + 4}px` }}
            onClick={() => toggleFolder(folder.id)}
          >
            <span class="shrink-0 text-v2-text-text-muted">
              <Show when={isCollapsed()} fallback={<IconChevronDown class="size-3.5" />}>
                <IconChevronRight class="size-3.5" />
              </Show>
            </span>
            <span class="shrink-0 text-amber-400/85">
              <Show when={isCollapsed()} fallback={<IconFolderOpen class="size-3.5" />}>
                <IconFolder class="size-3.5" />
              </Show>
            </span>
            <span class="min-w-0 flex-1 truncate font-medium">{folder.name}</span>
            <span class="shrink-0 text-[10px] text-v2-text-text-muted group-hover:hidden">{total()}</span>
            <div class="hidden shrink-0 items-center gap-0.5 group-hover:flex" onClick={(e) => e.stopPropagation()}>
              <button
                type="button"
                class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
                title={props.labels.newHost}
                onClick={() => props.onCreateHost(folder.id)}
              >
                <IconPlus class="size-3" />
              </button>
              <button
                type="button"
                class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
                title={props.labels.newFolder}
                onClick={() => props.onCreateFolder(folder.id)}
              >
                <IconFolderPlus class="size-3" />
              </button>
              <button
                type="button"
                class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-active hover:text-v2-text-text-strong"
                title={props.labels.edit}
                onClick={() => props.onRenameFolder(folder)}
              >
                <IconPencil class="size-3" />
              </button>
              <button
                type="button"
                class="rounded p-0.5 text-v2-text-text-muted hover:bg-rose-500/15 hover:text-rose-400"
                title={props.labels.delete}
                onClick={() => props.onDeleteFolder(folder)}
              >
                <IconTrash2 class="size-3" />
              </button>
            </div>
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
      {/* Toolbar */}
      <div class="flex items-center gap-1 border-b border-border-weak-base px-2 py-1.5">
        <div class="relative flex min-w-0 flex-1 items-center">
          <IconSearch class="pointer-events-none absolute left-2 size-3.5 text-v2-text-text-muted" />
          <input
            type="text"
            class="w-full rounded border border-border-weak-base bg-v2-background-bg-deep py-1 pl-7 pr-2 text-xs text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:border-border-strong-base focus:outline-none"
            placeholder={props.labels.searchHosts}
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
          />
        </div>
        <button
          type="button"
          class="shrink-0 rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
          title={props.labels.newHost}
          onClick={() => props.onCreateHost("")}
        >
          <IconPlus class="size-3.5" />
        </button>
        <button
          type="button"
          class="shrink-0 rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
          title={props.labels.newFolder}
          onClick={() => props.onCreateFolder("")}
        >
          <IconFolderPlus class="size-3.5" />
        </button>
        <button
          type="button"
          class="shrink-0 rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong disabled:opacity-40"
          title={props.labels.importSSHConfig}
          disabled={props.importing}
          onClick={() => props.onImportConfig()}
        >
          <IconDownload class="size-3.5" />
        </button>
        <button
          type="button"
          class="shrink-0 rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
          title={props.labels.refresh}
          onClick={() => props.onRefresh()}
        >
          <IconRefreshCw class={`size-3.5 ${props.loading ? "animate-spin" : ""}`} />
        </button>
      </div>

      {/* Tree */}
      <div class="min-h-0 flex-1 overflow-y-auto px-1 py-1.5">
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
    </div>
  )
}
