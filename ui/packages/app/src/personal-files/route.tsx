import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import { createStore, produce } from "solid-js/store"
import { useQuery } from "@tanstack/solid-query"
import { Title } from "@solidjs/meta"
import { Button } from "@opencode/ui/button"
import { FileIcon } from "@opencode/ui/file-icon"
import { FileUpload } from "@opencode/ui/file-upload"
import { ResizeHandle } from "@opencode/ui/resize-handle"
import { showToast } from "@opencode/ui/toast"
import {
  CodeMirrorEditor,
  analyzeTextMetrics,
  chunkLongLinesForPreview,
  type CodeMirrorEditorHandle,
} from "@opencode/ssh-ui"
import IconArrowUp from "~icons/lucide/arrow-up"
import IconCopy from "~icons/lucide/copy"
import IconDownload from "~icons/lucide/download"
import IconFolderOpen from "~icons/lucide/folder-open"
import IconFolderPlus from "~icons/lucide/folder-plus"
import IconLoader2 from "~icons/lucide/loader-2"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconSearch from "~icons/lucide/search"
import IconSparkles from "~icons/lucide/sparkles"
import IconWrapText from "~icons/lucide/wrap-text"
import IconX from "~icons/lucide/x"
import { useLanguage } from "@/runtime/i18n/language"
import { createApiForServer } from "@/runtime/server/api"
import { progressFetch } from "@/runtime/server/upload-progress"
import { ServerConnection, useServers } from "@/runtime/server/registry"
import { PierrePersonalTree } from "./pierre-personal-tree"

type Entry = { path: string; type: string }

const MAX_TEXT_PREVIEW_BYTES = 4 * 1024 * 1024
const MAX_MEDIA_PREVIEW_BYTES = 25 * 1024 * 1024
const HARD_HIGHLIGHT_MAX_BYTES = 2 * 1024 * 1024
const HARD_HIGHLIGHT_MAX_LINE = 32_000

const IMAGE_EXTS = new Set(["png", "jpg", "jpeg", "gif", "webp", "svg", "ico", "bmp", "avif"])
const AUDIO_EXTS = new Set(["mp3", "wav", "ogg", "flac", "m4a", "aac"])
const VIDEO_EXTS = new Set(["mp4", "webm", "mov", "m4v", "ogv"])
const BINARY_EXTS = new Set([
  "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "zst",
  "exe", "dll", "so", "dylib", "dmg", "pkg", "deb", "rpm", "msi", "apk",
  "wasm", "db", "sqlite", "sqlite3", "bin", "o", "a", "class", "jar",
  "woff", "woff2", "ttf", "otf", "eot",
  "doc", "docx", "xls", "xlsx", "ppt", "pptx",
])

const joinPath = (folder: string, name: string) => {
  if (!folder) return name
  if (folder.endsWith("/")) return `${folder}${name}`
  return `${folder}/${name}`
}

const basename = (path: string) => {
  const trimmed = path.length > 1 ? path.replace(/\/+$/, "") : path
  return trimmed.split("/").at(-1) || trimmed
}

const dirname = (path: string) => {
  const trimmed = path.length > 1 ? path.replace(/\/+$/, "") : path
  const idx = trimmed.lastIndexOf("/")
  if (idx < 0) return ""
  if (idx === 0) return "/"
  return trimmed.slice(0, idx)
}

const extOf = (path: string) => {
  const base = basename(path).toLowerCase()
  const dot = base.lastIndexOf(".")
  return dot > 0 ? base.slice(dot + 1) : ""
}

const isAbsolute = (path: string) => path.startsWith("/") || /^[A-Za-z]:\//.test(path)
const errMsg = (error: unknown) => (error instanceof Error ? error.message : String(error))

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "0 B"
  if (bytes < 1024) return `${bytes} B`
  const units = ["KB", "MB", "GB", "TB"]
  let value = bytes / 1024
  let i = 0
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024
    i++
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[i]}`
}

function toRelative(rootDir: string, absPath: string): string {
  const cleanRoot = rootDir.length > 1 ? rootDir.replace(/\/+$/, "") : rootDir
  const cleanAbs = absPath.length > 1 ? absPath.replace(/\/+$/, "") : absPath
  if (cleanRoot === "/") return cleanAbs.replace(/^\/+/, "")
  if (cleanAbs === cleanRoot) return ""
  if (cleanAbs.startsWith(`${cleanRoot}/`)) return cleanAbs.slice(cleanRoot.length + 1)
  return cleanAbs.replace(/^\/+/, "")
}

function toAbsolute(rootDir: string, relPath: string): string {
  const cleanRel = relPath.replace(/^\/+|\/+$/g, "")
  if (!cleanRel) return rootDir
  if (rootDir === "/") return `/${cleanRel}`
  return `${rootDir.replace(/\/+$/, "")}/${cleanRel}`
}

function looksBinary(bytes: Uint8Array): boolean {
  const sample = Math.min(bytes.byteLength, 4096)
  for (let i = 0; i < sample; i++) {
    if (bytes[i] === 0) return true
  }
  return false
}

function mimeForExt(ext: string): string {
  switch (ext) {
    case "png": return "image/png"
    case "jpg":
    case "jpeg": return "image/jpeg"
    case "gif": return "image/gif"
    case "webp": return "image/webp"
    case "svg": return "image/svg+xml"
    case "ico": return "image/x-icon"
    case "bmp": return "image/bmp"
    case "avif": return "image/avif"
    case "pdf": return "application/pdf"
    case "mp3": return "audio/mpeg"
    case "wav": return "audio/wav"
    case "ogg": return "audio/ogg"
    case "flac": return "audio/flac"
    case "m4a": return "audio/mp4"
    case "mp4": return "video/mp4"
    case "webm": return "video/webm"
    case "mov": return "video/quicktime"
    default: return "application/octet-stream"
  }
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Fallback below for non-secure HTTP contexts
  }
  try {
    const area = document.createElement("textarea")
    area.value = text
    area.style.position = "fixed"
    area.style.opacity = "0"
    document.body.appendChild(area)
    area.select()
    const ok = document.execCommand("copy")
    area.remove()
    return ok
  } catch {
    return false
  }
}

export default function PersonalFilesRoute() {
  const language = useLanguage()
  const servers = useServers()
  const [serverKey, setServerKey] = createSignal("")
  const selected = () => servers.list.find((conn) => ServerConnection.key(conn) === serverKey()) ?? servers.list[0]

  return (
    <section class="mx-[var(--shell-inline-inset,8px)] mb-[var(--shell-bottom-inset,8px)] mt-[var(--shell-top-inset,8px)] flex min-h-0 w-[calc(100%-2*var(--shell-inline-inset,8px))] min-w-0 flex-1 flex-col overflow-hidden rounded-[10px] bg-v2-background-bg-base shadow-[var(--v2-elevation-raised)]">
      <Title>{`${language.t("personalFiles.title")} · PineCode`}</Title>
      <Show when={servers.list.length > 1}>
        <header class="flex shrink-0 items-center justify-between gap-2 border-b border-border-weak-base px-3 py-1.5">
          <span class="text-xs font-medium text-v2-text-text-strong">{language.t("personalFiles.title")}</span>
          <select
            aria-label={language.t("personalFiles.server")}
            class="max-w-full min-w-0 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-0.5 text-xs text-v2-text-text-strong"
            value={selected() && ServerConnection.key(selected())}
            onChange={(event) => setServerKey(event.currentTarget.value)}
          >
            <For each={servers.list}>
              {(conn) => (
                <option value={ServerConnection.key(conn)}>
                  {servers.label(conn) || ServerConnection.key(conn)}
                </option>
              )}
            </For>
          </select>
        </header>
      </Show>
      <Show when={selected()} keyed>
        {(conn) => (
          <Show when={ServerConnection.http(conn)} keyed>
            {(server) => <PersonalWorkspace server={server} />}
          </Show>
        )}
      </Show>
    </section>
  )
}

type PreviewState =
  | { status: "idle" }
  | { status: "loading"; path: string }
  | { status: "error"; path: string; message: string }
  | { status: "text"; path: string; content: string; bytes: number }
  | { status: "media"; path: string; kind: "image" | "pdf" | "audio" | "video"; url: string; bytes: number }
  | { status: "binary"; path: string; bytes: number; reason: "binary" | "too-large" }

function PersonalWorkspace(props: { server: ServerConnection.HttpBase }) {
  const language = useLanguage()
  const t = language.t
  const api = createApiForServer({ server: props.server }).personal.files

  const [rootFolder, setRootFolder] = createSignal("")
  const [pathInput, setPathInput] = createSignal("")
  const [filter, setFilter] = createSignal("")
  const [sidebarWidth, setSidebarWidth] = createSignal(300)
  const [showMkdir, setShowMkdir] = createSignal(false)
  const [mkdirName, setMkdirName] = createSignal("")
  const [actionError, setActionError] = createSignal("")
  const [busy, setBusy] = createSignal(false)

  // Lazy tree state under the active root directory
  const [entriesByDir, setEntriesByDir] = createStore<Record<string, Entry[]>>({})
  const [expandedDirs, setExpandedDirs] = createStore<Record<string, boolean>>({})
  const [selectedRel, setSelectedRel] = createSignal<string | undefined>(undefined)
  const [selectedKind, setSelectedKind] = createSignal<"file" | "directory" | undefined>(undefined)

  // Preview pane state
  const [preview, setPreview] = createSignal<PreviewState>({ status: "idle" })
  const [wordWrap, setWordWrap] = createSignal(false)
  const [forceHighlight, setForceHighlight] = createSignal(false)
  const [detectedLang, setDetectedLang] = createSignal("text")
  let editorHandle: CodeMirrorEditorHandle | undefined
  let previewAbort: AbortController | undefined
  let activeObjectUrl: string | undefined

  const revokeObjectUrl = () => {
    if (activeObjectUrl) {
      URL.revokeObjectURL(activeObjectUrl)
      activeObjectUrl = undefined
    }
  }

  onCleanup(() => {
    previewAbort?.abort()
    revokeObjectUrl()
  })

  // Root listing via TanStack Query
  const listing = useQuery(() => ({
    ...api.list.queryOptions({ path: rootFolder() }),
    retry: false,
    refetchOnMount: "always" as const,
  }))

  const [cachedRoots, setCachedRoots] = createSignal<{ label: string; path: string }[]>([])
  const [cachedHome, setCachedHome] = createSignal("")
  const current = () => (listing.isPending ? undefined : listing.data)

  const resolvedRoot = createMemo(() => current()?.path ?? rootFolder())
  const roots = () => current()?.roots ?? cachedRoots()
  const home = () => current()?.home ?? cachedHome()

  const canGoUp = () => {
    const item = current()
    if (!item || item.path === undefined) return false
    if (item.parent) return true
    return !isAbsolute(item.path) && item.path.length > 0
  }

  // Sync root listing into entriesByDir[""]
  createEffect(() => {
    const res = current()
    if (!res) return
    if (res.roots) setCachedRoots(res.roots)
    if (res.home) setCachedHome(res.home)
    if (res.path !== undefined) setPathInput(res.path)
    setEntriesByDir("", res.data ?? [])
  })

  // Target directory for upload & mkdir (selected directory, or parent of selected file, or root)
  const activeTargetDir = createMemo(() => {
    const root = resolvedRoot()
    const rel = selectedRel()
    if (!rel) return root
    const abs = toAbsolute(root, rel)
    return selectedKind() === "directory" ? abs : dirname(abs) || root
  })

  const activeTargetRel = createMemo(() => toRelative(resolvedRoot(), activeTargetDir()))

  const navigateRoot = (nextPath: string) => {
    setActionError("")
    previewAbort?.abort()
    revokeObjectUrl()
    setPreview({ status: "idle" })
    setSelectedRel(undefined)
    setSelectedKind(undefined)
    setFilter("")
    setEntriesByDir(produce((draft) => {
      for (const k of Object.keys(draft)) delete draft[k]
    }))
    setExpandedDirs(produce((draft) => {
      for (const k of Object.keys(draft)) delete draft[k]
    }))
    setRootFolder(nextPath)
    setPathInput(nextPath)
  }

  const loadDirectory = async (relDir: string, force = false) => {
    if (!force && entriesByDir[relDir]) return
    const root = resolvedRoot()
    if (!root) return
    const absPath = toAbsolute(root, relDir)
    try {
      const res = await api.list({ path: absPath })
      setEntriesByDir(relDir, res.data ?? [])
    } catch (error) {
      setActionError(errMsg(error))
    }
  }

  const refreshDirectory = async (absDir?: string) => {
    const root = resolvedRoot()
    if (!absDir || absDir === root) {
      await listing.refetch()
      // Also refresh any currently expanded subdirectories
      const expanded = Object.entries(expandedDirs)
        .filter(([, open]) => open)
        .map(([k]) => k)
      await Promise.all(expanded.map((dir) => loadDirectory(dir, true)))
      return
    }
    const rel = toRelative(root, absDir)
    if (!rel) {
      await listing.refetch()
    } else {
      await loadDirectory(rel, true)
    }
  }

  // Build flat path list for @pierre/trees (directories end with "/")
  const treePaths = createMemo(() => {
    const root = resolvedRoot()
    const q = filter().trim().toLowerCase()
    const out: string[] = []

    const walk = (relDir: string) => {
      const entries = entriesByDir[relDir]
      if (!entries) return
      for (const entry of entries) {
        const rel = toRelative(root, entry.path)
        if (!rel) continue
        if (entry.type === "directory") {
          const dirPath = `${rel}/`
          const childLoaded = entriesByDir[rel]
          if (!q || rel.toLowerCase().includes(q)) {
            out.push(dirPath)
          }
          if ((expandedDirs[rel] || q) && childLoaded) {
            walk(rel)
          }
        } else if (!q || rel.toLowerCase().includes(q)) {
          out.push(rel)
        }
      }
    }

    walk("")
    return out
  })

  const expandedList = createMemo(() =>
    Object.entries(expandedDirs)
      .filter(([, open]) => open)
      .map(([dir]) => dir),
  )

  const openFilePreview = (relPath: string) => {
    const absPath = toAbsolute(resolvedRoot(), relPath)
    setSelectedRel(relPath)
    setSelectedKind("file")
    setForceHighlight(false)
    setDetectedLang("text")

    previewAbort?.abort()
    revokeObjectUrl()

    const controller = new AbortController()
    previewAbort = controller
    setPreview({ status: "loading", path: absPath })

    const ext = extOf(absPath)
    void api
      .download({ path: absPath }, { signal: controller.signal })
      .then((raw) => {
        if (controller.signal.aborted) return
        const bytes = new Uint8Array(raw)
        const size = bytes.byteLength

        if (IMAGE_EXTS.has(ext) || ext === "pdf" || AUDIO_EXTS.has(ext) || VIDEO_EXTS.has(ext)) {
          if (size > MAX_MEDIA_PREVIEW_BYTES) {
            setPreview({ status: "binary", path: absPath, bytes: size, reason: "too-large" })
            return
          }
          const kind = IMAGE_EXTS.has(ext)
            ? "image"
            : ext === "pdf"
              ? "pdf"
              : AUDIO_EXTS.has(ext)
                ? "audio"
                : "video"
          const blob = new Blob([raw], {
            type: mimeForExt(ext),
          })
          const url = URL.createObjectURL(blob)
          activeObjectUrl = url
          setPreview({ status: "media", path: absPath, kind, url, bytes: size })
          return
        }

        if (BINARY_EXTS.has(ext) || looksBinary(bytes)) {
          setPreview({ status: "binary", path: absPath, bytes: size, reason: "binary" })
          return
        }

        if (size > MAX_TEXT_PREVIEW_BYTES) {
          setPreview({ status: "binary", path: absPath, bytes: size, reason: "too-large" })
          return
        }

        const text = new TextDecoder("utf-8", { fatal: false }).decode(bytes)
        setPreview({ status: "text", path: absPath, content: text, bytes: size })
      })
      .catch((error) => {
        if (controller.signal.aborted) return
        setPreview({ status: "error", path: absPath, message: errMsg(error) })
      })
  }

  const downloadFile = async (absPath: string) => {
    if (busy()) return
    setBusy(true)
    setActionError("")
    try {
      const bytes = await api.download({ path: absPath })
      const url = URL.createObjectURL(new Blob([bytes], { type: "application/octet-stream" }))
      const anchor = document.createElement("a")
      anchor.href = url
      anchor.download = basename(absPath)
      anchor.click()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch (error) {
      setActionError(errMsg(error))
    } finally {
      setBusy(false)
    }
  }

  const handleMkdir = async () => {
    const value = mkdirName().trim()
    if (!value || value === "." || value === ".." || /[\\/]/.test(value)) {
      setActionError(t("personalFiles.invalidName"))
      return
    }
    const targetAbs = activeTargetDir()
    const targetRel = activeTargetRel()
    setBusy(true)
    setActionError("")
    try {
      await api.mkdir({ path: joinPath(targetAbs, value) })
      setMkdirName("")
      setShowMkdir(false)
      if (targetRel) setExpandedDirs(targetRel, true)
      await refreshDirectory(targetAbs)
    } catch (error) {
      setActionError(errMsg(error))
    } finally {
      setBusy(false)
    }
  }

  const textMetrics = createMemo(() => {
    const p = preview()
    return p.status === "text" ? analyzeTextMetrics(p.content) : undefined
  })

  const perfMode = createMemo(() => {
    const m = textMetrics()
    return !!m && m.isLargeOrLongLine && !forceHighlight()
  })

  const canForceHighlight = createMemo(() => {
    const m = textMetrics()
    return !!m && m.bytes <= HARD_HIGHLIGHT_MAX_BYTES && m.maxLineLength <= HARD_HIGHLIGHT_MAX_LINE
  })

  const previewChunked = createMemo(() => {
    const m = textMetrics()
    return !!m && m.hasExtremeLongLine
  })

  const displayedText = createMemo(() => {
    const p = preview()
    if (p.status !== "text") return ""
    return previewChunked() ? chunkLongLinesForPreview(p.content) : p.content
  })

  const rootEntryCounts = createMemo(() => {
    const entries = entriesByDir[""] ?? []
    let dirs = 0
    let files = 0
    for (const e of entries) {
      if (e.type === "directory") dirs++
      else files++
    }
    return { dirs, files }
  })

  return (
    <div class="flex min-h-0 flex-1 flex-col md:flex-row">
      {/* Left Sidebar: Matches Project File Explorer (@pierre/trees) */}
      <aside
        class="relative flex min-h-0 shrink-0 flex-col border-b border-border-weak-base md:border-b-0 md:border-r"
        style={{ width: `${sidebarWidth()}px` }}
      >
        {/* Roots + Path Jump */}
        <div class="flex shrink-0 flex-col gap-1.5 border-b border-border-weak-base px-2.5 py-2">
          <Show when={roots().length > 0}>
            <div class="no-scrollbar flex items-center gap-1 overflow-x-auto">
              <For each={roots()}>
                {(root) => (
                  <button
                    type="button"
                    class="shrink-0 rounded px-2 py-0.5 text-[11px] font-medium transition-colors"
                    classList={{
                      "bg-surface-base-active text-v2-text-text-strong": resolvedRoot() === root.path,
                      "text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base":
                        resolvedRoot() !== root.path,
                    }}
                    onClick={() => navigateRoot(root.path)}
                  >
                    {home() && root.path === home() ? t("personalFiles.home") : root.label}
                  </button>
                )}
              </For>
            </div>
          </Show>

          <form
            class="flex items-center gap-1"
            onSubmit={(event) => {
              event.preventDefault()
              const target = pathInput().trim()
              if (target === rootFolder() || target === resolvedRoot()) {
                void refreshDirectory(resolvedRoot())
                return
              }
              navigateRoot(target)
            }}
          >
            <button
              type="button"
              class="inline-flex size-6 shrink-0 items-center justify-center rounded text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base disabled:opacity-35"
              title={t("personalFiles.up")}
              disabled={!canGoUp()}
              onClick={() => navigateRoot(current()?.parent ?? "")}
            >
              <IconArrowUp class="size-3.5" />
            </button>
            <input
              class="h-6 min-w-0 flex-1 rounded border border-border-weak-base bg-v2-background-bg-deep px-2 font-mono text-[11px] text-v2-text-text-strong focus:outline-none"
              aria-label={t("personalFiles.path")}
              placeholder={home() || "/"}
              value={pathInput()}
              onInput={(event) => setPathInput(event.currentTarget.value)}
            />
            <button
              type="button"
              class="inline-flex size-6 shrink-0 items-center justify-center rounded text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
              title={t("personalFiles.refresh")}
              onClick={() => void refreshDirectory(resolvedRoot())}
            >
              <IconRefreshCw class={`size-3.5 ${listing.isFetching ? "animate-spin" : ""}`} />
            </button>
          </form>

          {/* Filter + New Folder + Upload */}
          <div class="flex items-center gap-1">
            <div class="relative flex min-w-0 flex-1 items-center">
              <IconSearch class="pointer-events-none absolute left-2 size-3 text-v2-text-text-muted" />
              <input
                type="text"
                class="h-6 w-full rounded border border-border-weak-base bg-v2-background-bg-deep pl-6 pr-6 text-[11px] text-v2-text-text-strong placeholder:text-v2-text-text-muted/70 focus:outline-none"
                placeholder={t("personalFiles.filterPlaceholder")}
                value={filter()}
                onInput={(e) => setFilter(e.currentTarget.value)}
              />
              <Show when={filter()}>
                <button
                  type="button"
                  class="absolute right-1.5 text-v2-text-text-muted hover:text-v2-text-text-base"
                  onClick={() => setFilter("")}
                >
                  <IconX class="size-3" />
                </button>
              </Show>
            </div>
            <button
              type="button"
              class="inline-flex size-6 shrink-0 items-center justify-center rounded text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-base"
              title={t("personalFiles.mkdir")}
              onClick={() => {
                setShowMkdir((v) => !v)
                setActionError("")
              }}
            >
              <IconFolderPlus class="size-3.5" />
            </button>
            <FileUpload
              folder={activeTargetDir()}
              disabled={!current()?.data}
              refresh={(dir) => {
                const rel = toRelative(resolvedRoot(), dir)
                if (rel) setExpandedDirs(rel, true)
                void refreshDirectory(dir)
              }}
              labels={{
                upload: t("personalFiles.upload"),
                cancel: t("personalFiles.cancel"),
                done: t("personalFiles.done"),
                cancelled: t("personalFiles.cancelled"),
                target: t("personalFiles.target"),
              }}
              upload={async (dir, file, progress, signal) => {
                await createApiForServer({ server: props.server, fetch: progressFetch(progress) }).personal.files.upload(
                  { path: joinPath(dir, file.name), payload: file },
                  { signal },
                )
              }}
            />
          </div>

          <Show when={showMkdir()}>
            <form
              class="flex items-center gap-1 pt-0.5"
              onSubmit={(event) => {
                event.preventDefault()
                void handleMkdir()
              }}
            >
              <input
                class="h-6 min-w-0 flex-1 rounded border border-border-weak-base bg-v2-background-bg-deep px-2 text-[11px] text-v2-text-text-strong focus:outline-none"
                aria-label={t("personalFiles.folderName")}
                placeholder={`${t("personalFiles.folderName")} (${basename(activeTargetDir())})`}
                value={mkdirName()}
                onInput={(e) => setMkdirName(e.currentTarget.value)}
                autofocus
              />
              <Button type="submit" size="small" disabled={busy() || !mkdirName().trim()}>
                {t("personalFiles.mkdir")}
              </Button>
            </form>
          </Show>

          <Show when={listing.error ? errMsg(listing.error) : actionError()}>
            {(detail) => (
              <p role="alert" class="break-words text-[11px] text-text-critical-base">
                {t("personalFiles.failed")} {detail()}
              </p>
            )}
          </Show>
        </div>

        {/* @pierre/trees File Tree */}
        <div class="relative min-h-0 flex-1 overflow-hidden">
          <Show when={!current() && listing.isFetching}>
            <div class="flex h-full items-center justify-center gap-2 text-xs text-v2-text-text-muted">
              <IconLoader2 class="size-4 animate-spin" />
              <span>{t("personalFiles.loading")}</span>
            </div>
          </Show>
          <Show when={current() && treePaths().length === 0}>
            <div class="flex h-full items-center justify-center px-4 text-center text-xs text-v2-text-text-muted">
              {filter().trim() ? t("personalFiles.noMatches") : t("personalFiles.empty")}
            </div>
          </Show>
          <Show when={current() && treePaths().length > 0}>
            <PierrePersonalTree
              rootKey={resolvedRoot()}
              paths={treePaths()}
              expandedPaths={expandedList()}
              selectedPath={selectedRel()}
              onExpansionChange={(relDir, expanded) => {
                setExpandedDirs(relDir, expanded)
                if (expanded) void loadDirectory(relDir)
              }}
              onFileSelect={(relPath) => openFilePreview(relPath)}
              onDirectorySelect={(relDir) => {
                setSelectedRel(relDir)
                setSelectedKind("directory")
              }}
              onDirectoryDoubleClick={(relDir) => {
                navigateRoot(toAbsolute(resolvedRoot(), relDir))
              }}
            />
          </Show>
        </div>

        <ResizeHandle
          direction="horizontal"
          size={sidebarWidth()}
          min={220}
          max={560}
          onResize={setSidebarWidth}
        />
      </aside>

      {/* Right Pane: File Preview & Actions */}
      <div class="flex min-h-0 min-w-0 flex-1 flex-col bg-v2-background-bg-deep">
        <Show
          when={preview().status !== "idle"}
          fallback={
            <div class="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
              <IconFolderOpen class="size-10 text-v2-text-text-muted/50" />
              <div class="flex flex-col gap-1">
                <span class="font-mono text-xs font-medium text-v2-text-text-strong">{resolvedRoot() || "/"}</span>
                <span class="text-xs text-v2-text-text-muted">
                  {t("personalFiles.summary", {
                    dirs: rootEntryCounts().dirs,
                    files: rootEntryCounts().files,
                  })}
                </span>
                <span class="text-[11px] text-v2-text-text-muted/80">{t("personalFiles.selectHint")}</span>
              </div>
            </div>
          }
        >
          {(() => {
            const p = () => preview()
            const activePath = () => {
              const cur = p()
              return cur.status === "idle" ? "" : cur.path
            }
            const fileBytes = () => {
              const cur = p()
              return cur.status === "text" || cur.status === "media" || cur.status === "binary" ? cur.bytes : undefined
            }

            return (
              <>
                {/* Preview Header */}
                <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border-weak-base bg-v2-background-bg-base px-4 py-2">
                  <div class="flex min-w-0 flex-1 items-center gap-2">
                    <FileIcon node={{ path: activePath(), type: "file" }} class="size-4 shrink-0" />
                    <span class="truncate text-xs font-medium text-v2-text-text-strong" title={activePath()}>
                      {basename(activePath())}
                    </span>
                    <span
                      class="hidden truncate font-mono text-[11px] text-v2-text-text-muted lg:inline"
                      title={activePath()}
                    >
                      {dirname(activePath())}
                    </span>
                    <Show when={fileBytes() !== undefined}>
                      <span class="shrink-0 rounded border border-border-weak-base px-1.5 py-0.5 font-mono text-[10px] text-v2-text-text-muted">
                        {p().status === "text" && textMetrics()
                          ? `${detectedLang()} · ${textMetrics()!.lines.toLocaleString()} ${t("ssh.fileLines")} · ${formatBytes(fileBytes()!)}`
                          : formatBytes(fileBytes()!)}
                      </span>
                    </Show>
                  </div>

                  <div class="flex shrink-0 items-center gap-1.5">
                    <Show when={p().status === "text"}>
                      <button
                        type="button"
                        class="inline-flex items-center gap-1 rounded border border-border-weak-base px-2 py-1 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
                        title="Ctrl+F"
                        onClick={() => editorHandle?.openSearch()}
                      >
                        <IconSearch class="size-3" />
                        {t("ssh.fileFind")}
                      </button>
                      <button
                        type="button"
                        class="inline-flex items-center gap-1 rounded border px-2 py-1 text-[11px] transition-colors"
                        style={
                          wordWrap()
                            ? {
                                "border-color": "var(--ssh-info-border)",
                                "background-color": "var(--ssh-info-soft)",
                                color: "var(--ssh-info)",
                              }
                            : undefined
                        }
                        classList={{
                          "border-border-weak-base text-v2-text-text-base hover:bg-surface-base-hover": !wordWrap(),
                        }}
                        onClick={() => setWordWrap((v) => !v)}
                      >
                        <IconWrapText class="size-3" />
                        {t("ssh.fileWordWrap")}
                      </button>
                    </Show>

                    <button
                      type="button"
                      class="inline-flex items-center gap-1 rounded border border-border-weak-base px-2 py-1 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
                      onClick={() => {
                        void copyText(activePath()).then((ok) => {
                          if (ok) showToast({ title: t("personalFiles.copiedPath") })
                        })
                      }}
                    >
                      <IconCopy class="size-3" />
                      {t("personalFiles.copyPath")}
                    </button>

                    <Button
                      size="small"
                      disabled={busy()}
                      onClick={() => void downloadFile(activePath())}
                    >
                      <IconDownload class="size-3.5" />
                      {t("personalFiles.download")}
                    </Button>
                  </div>
                </div>

                {/* Large / Long-line Notice for text files */}
                <Show when={p().status === "text" && (perfMode() || previewChunked())}>
                  <div
                    class="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-1.5 text-xs"
                    style={{
                      "border-color": "var(--ssh-info-border)",
                      "background-color": "var(--ssh-info-soft)",
                      color: "var(--ssh-info)",
                    }}
                  >
                    <span>
                      {previewChunked()
                        ? t("ssh.fileLongLineNotice", {
                            maxChars: (textMetrics()?.maxLineLength ?? 0).toLocaleString(),
                          })
                        : t("ssh.fileLargePerfNotice")}
                    </span>
                    <Show when={perfMode() && canForceHighlight()}>
                      <button
                        type="button"
                        class="inline-flex shrink-0 items-center gap-1 rounded border px-2 py-0.5 text-[11px] hover:opacity-85"
                        style={{ "border-color": "var(--ssh-info-border)" }}
                        onClick={() => setForceHighlight(true)}
                      >
                        <IconSparkles class="size-3" />
                        {t("ssh.fileForceHighlight")}
                      </button>
                    </Show>
                  </div>
                </Show>

                {/* Preview Body */}
                <Show when={p().status === "loading"}>
                  <div class="flex flex-1 items-center justify-center gap-2 text-xs text-v2-text-text-muted">
                    <IconLoader2 class="size-4 animate-spin" />
                    <span>{t("personalFiles.loading")}</span>
                  </div>
                </Show>

                <Show when={p().status === "error"}>
                  {(() => {
                    const cur = p() as Extract<PreviewState, { status: "error" }>
                    return (
                      <div class="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center">
                        <p class="text-xs text-text-critical-base">{cur.message}</p>
                        <Button size="small" onClick={() => void downloadFile(cur.path)}>
                          {t("personalFiles.download")}
                        </Button>
                      </div>
                    )
                  })()}
                </Show>

                <Show when={p().status === "text"}>
                  <CodeMirrorEditor
                    value={displayedText()}
                    filename={basename(activePath())}
                    readOnly
                    lineWrapping={wordWrap()}
                    performanceMode={perfMode()}
                    onLanguageDetected={(lang) => setDetectedLang(lang)}
                    onReady={(handle) => {
                      editorHandle = handle
                    }}
                  />
                </Show>

                <Show when={p().status === "media"}>
                  {(() => {
                    const cur = p() as Extract<PreviewState, { status: "media" }>
                    return (
                      <div class="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4">
                        <Show when={cur.kind === "image"}>
                          <img
                            src={cur.url}
                            alt={basename(cur.path)}
                            class="max-h-full max-w-full rounded border border-border-weak-base object-contain shadow"
                          />
                        </Show>
                        <Show when={cur.kind === "pdf"}>
                          <iframe
                            src={cur.url}
                            title={basename(cur.path)}
                            class="h-full w-full rounded border border-border-weak-base"
                            style={{ "background-color": "#ffffff" }}
                          />
                        </Show>
                        <Show when={cur.kind === "audio"}>
                          <audio src={cur.url} controls class="w-full max-w-md" />
                        </Show>
                        <Show when={cur.kind === "video"}>
                          <video src={cur.url} controls class="max-h-full max-w-full rounded shadow" />
                        </Show>
                      </div>
                    )
                  })()}
                </Show>

                <Show when={p().status === "binary"}>
                  {(() => {
                    const cur = p() as Extract<PreviewState, { status: "binary" }>
                    return (
                      <div class="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
                        <FileIcon node={{ path: cur.path, type: "file" }} class="size-10" />
                        <div class="flex flex-col gap-1">
                          <span class="text-sm font-medium text-v2-text-text-strong">{basename(cur.path)}</span>
                          <span class="text-xs text-v2-text-text-muted">
                            {cur.reason === "too-large"
                              ? t("personalFiles.tooLargeNotice", { size: formatBytes(cur.bytes) })
                              : t("personalFiles.binaryNotice", { size: formatBytes(cur.bytes) })}
                          </span>
                        </div>
                        <Button size="small" disabled={busy()} onClick={() => void downloadFile(cur.path)}>
                          <IconDownload class="size-3.5" />
                          {t("personalFiles.download")}
                        </Button>
                      </div>
                    )
                  })()}
                </Show>
              </>
            )
          })()}
        </Show>
      </div>
    </div>
  )
}
