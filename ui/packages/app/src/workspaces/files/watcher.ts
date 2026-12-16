import type { FileNode } from "@/runtime/server/types"
import type { OpenCodeEvent } from "@opencode/client/promise"

type WatcherEvent = Extract<OpenCodeEvent, { type: "filesystem.changed" }>

type WatcherOps = {
  normalize: (input: string) => string
  hasFile: (path: string) => boolean
  isOpen?: (path: string) => boolean
  loadFile: (path: string) => void
  node: (path: string) => FileNode | undefined
  isDirLoaded: (path: string) => boolean
  refreshDir: (path: string) => void
}

export function invalidateFromWatcher(event: WatcherEvent, ops: WatcherOps) {
  const raw = ops.normalize(event.data.file)
  const path = raw === "." ? "" : raw

  if (!path) {
    if (event.data.event === "change" && ops.isDirLoaded("")) {
      ops.refreshDir("")
    }
    return
  }

  if (path === ".git" || path.startsWith(".git/") || path.startsWith(".git\\")) return

  if (ops.hasFile(path) || ops.isOpen?.(path)) {
    ops.loadFile(path)
  }

  if (event.data.event === "change") {
    if (ops.node(path)?.type !== "directory") return

    if (!ops.isDirLoaded(path)) return
    ops.refreshDir(path)

    return
  }

  // Paths keep the native separator, so a Windows event names `src\sub\a.ts`.
  const parts = path.split(/[/\\]/).filter(Boolean)
  const parent = parts.slice(0, -1).join("/")

  if (ops.isDirLoaded(parent)) {
    ops.refreshDir(parent)
    return
  }

  // When a tool creates a file inside a brand-new nested directory (e.g. `newdir/a.ts`),
  // walk up to the nearest loaded ancestor and refresh it if the intermediate folder is not yet in the tree.
  for (let i = parts.length - 1; i >= 1; i--) {
    const ancestor = parts.slice(0, i - 1).join("/")
    const child = parts.slice(0, i).join("/")
    if (ops.isDirLoaded(ancestor)) {
      if (!ops.node(child)) {
        ops.refreshDir(ancestor)
      }
      return
    }
  }
}
