import { IconButton } from "@opencode/ui/icon-button"
import { Tooltip } from "@opencode/ui/tooltip"
import { usePlugin, type MountedSession } from "@opencode/plugin/gui"
import { createEffect, createSignal, For, onCleanup, Show, untrack } from "solid-js"
import IconPlus from "~icons/lucide/plus"
import IconSearch from "~icons/lucide/search"
import IconTrash2 from "~icons/lucide/trash-2"
import IconX from "~icons/lucide/x"
import { TerminalViewport, type TerminalViewportHandle } from "./viewport"

type TerminalSessionItem = {
  id: string
  directory: string
  currentCwd?: string
  title: string
  shell: string
  shellPath: string
  status: "starting" | "running" | "exited" | "closed"
  cols: number
  rows: number
  pid: number
  exitCode: number
  time: {
    created: number
    lastActive: number
    ended?: number
  }
}

type TerminalPanelProps = {
  session: MountedSession
  visible: boolean
}

export default function TerminalPanel(props: TerminalPanelProps) {
  const ctx = usePlugin()
  const [items, setItems] = createSignal<TerminalSessionItem[]>([])
  const [activeID, setActiveID] = createSignal<string | undefined>(undefined)
  const [loading, setLoading] = createSignal(false)
  const [errorMsg, setErrorMsg] = createSignal<string | undefined>(undefined)
  const [editingID, setEditingID] = createSignal<string | undefined>(undefined)
  const [editingTitle, setEditingTitle] = createSignal("")
  const [restoreCount, setRestoreCount] = createSignal(0)
  const [restoring, setRestoring] = createSignal(false)

  const handles = new Map<string, TerminalViewportHandle>()
  let autoCreatedForDir = ""

  const directory = () => props.session.directory

  const loadTerminals = async (dir: string, autoCreateIfEmpty: boolean) => {
    if (!dir) return
    setLoading(true)
    setErrorMsg(undefined)
    try {
      const [res, restoreRes] = await Promise.all([
        props.session.server.client.terminal.list({ directory: dir }),
        props.session.server.client.terminal.restore.list({ directory: dir }).catch(() => ({ data: [] })),
      ])
      const list = (res.data ?? []) as TerminalSessionItem[]
      const savedList = restoreRes.data ?? []
      setRestoreCount(savedList.length)
      setItems(list)
      const current = untrack(activeID)
      if (current && list.some((item) => item.id === current)) {
        // keep current selection
      } else if (list.length > 0) {
        setActiveID(list[0].id)
      } else if (savedList.length > 0) {
        setActiveID(undefined)
      } else if (autoCreateIfEmpty && autoCreatedForDir !== dir) {
        autoCreatedForDir = dir
        await createTerminal(dir)
      } else {
        setActiveID(undefined)
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : ctx.t("createFailed"))
    } finally {
      setLoading(false)
    }
  }

  const createTerminal = async (dir = directory()) => {
    if (!dir) return
    setErrorMsg(undefined)
    try {
      const created = await props.session.server.client.terminal.create({
        directory: dir,
      })
      setItems((prev) => (prev.some((item) => item.id === created.id) ? prev : [...prev, created]))
      setActiveID(created.id)
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : ctx.t("createFailed"))
    }
  }

  const closeTerminal = async (id: string) => {
    handles.delete(id)
    setItems((prev) => {
      const next = prev.filter((item) => item.id !== id)
      if (untrack(activeID) === id) {
        setActiveID(next[0]?.id)
      }
      return next
    })
    try {
      await props.session.server.client.terminal.delete({ id })
    } catch {
      // ignore already-deleted terminal
    }
  }

  const restoreSavedTerminals = async () => {
    const dir = directory()
    if (!dir || restoring()) return
    setRestoring(true)
    setErrorMsg(undefined)
    try {
      const res = await props.session.server.client.terminal.restore.apply({ directory: dir })
      const restored = (res.data ?? []) as TerminalSessionItem[]
      setRestoreCount(0)
      if (restored.length > 0) {
        setItems((prev) => {
          const seen = new Set(prev.map((x) => x.id))
          return [...prev, ...restored.filter((x) => !seen.has(x.id))]
        })
        setActiveID(restored[0].id)
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : ctx.t("createFailed"))
    } finally {
      setRestoring(false)
    }
  }

  const dismissRestore = async () => {
    const dir = directory()
    setRestoreCount(0)
    if (!dir) return
    try {
      await props.session.server.client.terminal.restore.clear({ directory: dir })
    } catch {
      // ignore transient clear failure
    }
  }

  const commitRename = async (id: string) => {
    const title = editingTitle().trim()
    setEditingID(undefined)
    if (!title) return
    setItems((prev) => prev.map((item) => (item.id === id ? { ...item, title } : item)))
    try {
      await props.session.server.client.terminal.update({ id, title })
    } catch {
      // ignore transient rename failure
    }
  }

  createEffect(() => {
    const dir = directory()
    const visible = props.visible
    if (!dir || !visible) return
    void loadTerminals(dir, true)
  })

  createEffect(() => {
    const server = props.session.server
    const dir = directory()
    const stop = server.data.on("terminal.updated" as never, (event: unknown) => {
      const info = (event as { data?: { info?: TerminalSessionItem } })?.data?.info
      if (!info || info.directory !== dir) return
      setItems((prev) => {
        if (info.status === "closed") {
          const next = prev.filter((item) => item.id !== info.id)
          if (untrack(activeID) === info.id) setActiveID(next[0]?.id)
          return next
        }
        const idx = prev.findIndex((item) => item.id === info.id)
        if (idx === -1) return [...prev, info]
        const next = prev.slice()
        next[idx] = info
        return next
      })
    })
    onCleanup(stop)
  })

  const activeHandle = () => {
    const id = activeID()
    return id ? handles.get(id) : undefined
  }

  return (
    <div class="pinecode-terminal-root">
      <div class="flex h-9 shrink-0 items-center justify-between gap-2 border-b border-v2-border-border-base bg-v2-background-bg-base/70 px-2">
        <div class="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
          <For each={items()}>
            {(item) => {
              const isActive = () => activeID() === item.id
              const isEditing = () => editingID() === item.id
              return (
                <div
                  role="tab"
                  aria-selected={isActive()}
                  title={item.currentCwd || item.directory}
                  class="group flex h-7 max-w-48 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-2 text-12-regular transition-colors"
                  classList={{
                    "border-v2-border-border-base bg-v2-background-bg-base text-v2-text-text-base": isActive(),
                    "border-transparent text-v2-text-text-muted hover:bg-v2-overlay-simple-overlay-hover": !isActive(),
                  }}
                  onClick={() => setActiveID(item.id)}
                  onDblClick={() => {
                    setEditingID(item.id)
                    setEditingTitle(item.title)
                  }}
                >
                  <span
                    class="size-1.5 shrink-0 rounded-full"
                    classList={{
                      "bg-icon-success-base": item.status === "running",
                      "bg-icon-warning-base": item.status === "starting",
                      "bg-v2-text-text-muted/50": item.status === "exited" || item.status === "closed",
                    }}
                  />
                  <Show
                    when={!isEditing()}
                    fallback={
                      <input
                        type="text"
                        value={editingTitle()}
                        placeholder={ctx.t("renamePlaceholder")}
                        class="w-24 bg-transparent text-12-regular text-v2-text-text-base outline-none"
                        onInput={(e) => setEditingTitle(e.currentTarget.value)}
                        onBlur={() => void commitRename(item.id)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") {
                            e.preventDefault()
                            void commitRename(item.id)
                          } else if (e.key === "Escape") {
                            setEditingID(undefined)
                          }
                        }}
                        onClick={(e) => e.stopPropagation()}
                      />
                    }
                  >
                    <span class="truncate">{item.title}</span>
                  </Show>
                  <button
                    type="button"
                    aria-label={ctx.t("close")}
                    class="ml-0.5 inline-flex size-4 shrink-0 items-center justify-center rounded opacity-60 hover:bg-v2-overlay-simple-overlay-hover hover:opacity-100"
                    onClick={(e) => {
                      e.stopPropagation()
                      void closeTerminal(item.id)
                    }}
                  >
                    <IconX class="size-3" />
                  </button>
                </div>
              )
            }}
          </For>

          <Tooltip value={ctx.t("new")} placement="bottom">
            <IconButton
              icon={<IconPlus class="size-3.5" />}
              variant="ghost"
              size="small"
              aria-label={ctx.t("new")}
              onClick={() => void createTerminal()}
            />
          </Tooltip>
        </div>

        <div class="flex shrink-0 items-center gap-0.5">
          <Tooltip value={ctx.t("search")} placement="bottom">
            <IconButton
              icon={<IconSearch class="size-3.5" />}
              variant="ghost"
              size="small"
              aria-label={ctx.t("search")}
              onClick={() => activeHandle()?.toggleSearch()}
            />
          </Tooltip>
          <Tooltip value={ctx.t("clear")} placement="bottom">
            <IconButton
              icon={<IconTrash2 class="size-3.5" />}
              variant="ghost"
              size="small"
              aria-label={ctx.t("clear")}
              onClick={() => activeHandle()?.clear()}
            />
          </Tooltip>
        </div>
      </div>

      <Show when={restoreCount() > 0}>
        <div class="flex shrink-0 items-center justify-between gap-2 border-b border-v2-border-border-base bg-v2-background-bg-base/60 px-3 py-1.5 text-12-regular text-v2-text-text-base">
          <span>{ctx.t("restoreAvailable", { count: restoreCount() })}</span>
          <div class="flex items-center gap-1.5">
            <button
              type="button"
              disabled={restoring()}
              class="rounded border border-v2-border-border-base bg-v2-background-bg-base px-2 py-0.5 text-12-medium hover:bg-v2-overlay-simple-overlay-hover disabled:opacity-50"
              onClick={() => void restoreSavedTerminals()}
            >
              {ctx.t("restoreAction")}
            </button>
            <button
              type="button"
              class="rounded px-1.5 py-0.5 text-12-regular text-v2-text-text-muted hover:text-v2-text-text-base"
              onClick={() => void dismissRestore()}
            >
              {ctx.t("restoreDismiss")}
            </button>
          </div>
        </div>
      </Show>

      <Show when={errorMsg()}>
        {(msg) => (
          <div class="border-b border-v2-state-border-danger bg-v2-state-bg-danger px-3 py-1.5 text-12-regular text-v2-state-fg-danger">
            {msg()}
          </div>
        )}
      </Show>

      <Show
        when={items().length > 0}
        fallback={
          <div class="flex flex-1 flex-col items-center justify-center gap-2 p-4 text-12-regular text-v2-text-text-muted">
            <span>{loading() ? ctx.t("connecting") : ctx.t("empty")}</span>
            <Show when={!loading()}>
              <button
                type="button"
                class="inline-flex items-center gap-1.5 rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-1.5 text-12-medium text-v2-text-text-base hover:bg-v2-overlay-simple-overlay-hover"
                onClick={() => void createTerminal()}
              >
                <IconPlus class="size-3.5" />
                <span>{ctx.t("new")}</span>
              </button>
            </Show>
          </div>
        }
      >
        <div class="relative flex flex-1 min-h-0 flex-col">
          <For each={items()}>
            {(item) => (
              <TerminalViewport
                terminalID={item.id}
                serverURL={props.session.server.url}
                active={activeID() === item.id}
                visible={props.visible}
                onTitle={(title) =>
                  setItems((prev) => prev.map((row) => (row.id === item.id ? { ...row, title } : row)))
                }
                onExit={(code) =>
                  setItems((prev) =>
                    prev.map((row) => (row.id === item.id ? { ...row, status: "exited", exitCode: code } : row)),
                  )
                }
                onRef={(handle) => handles.set(item.id, handle)}
              />
            )}
          </For>
        </div>
      </Show>
    </div>
  )
}
