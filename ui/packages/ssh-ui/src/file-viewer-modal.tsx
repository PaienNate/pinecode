import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import { Portal } from "solid-js/web"
import IconCode from "~icons/lucide/code"
import IconCopy from "~icons/lucide/copy"
import IconLoader2 from "~icons/lucide/loader-2"
import IconPencil from "~icons/lucide/pencil"
import IconSave from "~icons/lucide/save"
import IconSparkles from "~icons/lucide/sparkles"
import IconX from "~icons/lucide/x"
import { formatBytes } from "./format"
import { type SSHLabels } from "./labels"
import { type SSHHighlightFn, type SSHHighlightToken } from "./types"

const ROW_HEIGHT = 20
const OVERSCAN = 18
const AUTO_HIGHLIGHT_MAX_BYTES = 160 * 1024
const AUTO_HIGHLIGHT_MAX_LINES = 3500
const HARD_HIGHLIGHT_MAX_BYTES = 512 * 1024

type FileViewerModalProps = {
  path: string
  content: string
  truncated: boolean
  loading: boolean
  saving: boolean
  labels: SSHLabels
  highlightCode?: SSHHighlightFn
  onCopy: (text: string) => void
  onSave: (nextContent: string) => Promise<void>
  onClose: () => void
}

/**
 * High-performance SFTP file viewer & editor:
 * - Windowed virtualized code preview (renders only ~60 visible DOM rows even
 *   for 50,000-line files).
 * - Automatic syntax highlighting via host-injected highlighter (e.g.
 *   @pierre/highlights) with safe size/line caps so opening huge logs never
 *   stalls the browser main thread.
 * - One-click switch to raw Edit mode with Ctrl+S / Cmd+S save support.
 */
export function FileViewerModal(props: FileViewerModalProps) {
  const [mode, setMode] = createSignal<"preview" | "edit">("preview")
  const [draft, setDraft] = createSignal("")
  const [dirty, setDirty] = createSignal(false)
  const [forceHighlight, setForceHighlight] = createSignal(false)
  const [highlighting, setHighlighting] = createSignal(false)
  const [detectedLang, setDetectedLang] = createSignal("text")
  const [highlightedLines, setHighlightedLines] = createSignal<SSHHighlightToken[][] | undefined>(undefined)

  const [scrollTop, setScrollTop] = createSignal(0)
  const [viewportHeight, setViewportHeight] = createSignal(520)

  let scrollEl: HTMLDivElement | undefined

  // Sync incoming fetched content into local draft whenever path/content changes
  createEffect(() => {
    setDraft(props.content)
    setDirty(false)
    setForceHighlight(false)
    setHighlightedLines(undefined)
    setScrollTop(0)
  })

  const rawLines = createMemo(() => draft().split("\n"))
  const byteSize = createMemo(() => new TextEncoder().encode(draft()).length)

  const isLargeFile = createMemo(
    () => byteSize() > AUTO_HIGHLIGHT_MAX_BYTES || rawLines().length > AUTO_HIGHLIGHT_MAX_LINES,
  )
  const canForceHighlight = createMemo(() => byteSize() <= HARD_HIGHLIGHT_MAX_BYTES)
  const filename = createMemo(() => props.path.split("/").pop() || props.path)

  // Tokenize when in preview mode and within performance thresholds (or forced)
  createEffect(() => {
    if (props.loading || mode() !== "preview") return
    const fn = props.highlightCode
    if (!fn) {
      setHighlightedLines(undefined)
      return
    }
    if (isLargeFile() && !forceHighlight()) {
      setHighlightedLines(undefined)
      return
    }
    const text = draft()
    const file = filename()
    let cancelled = false
    setHighlighting(true)
    void fn(text, file)
      .then((res) => {
        if (cancelled) return
        if (res) {
          setDetectedLang(res.language)
          setHighlightedLines(res.lines)
        } else {
          setHighlightedLines(undefined)
        }
      })
      .catch(() => {
        if (!cancelled) setHighlightedLines(undefined)
      })
      .finally(() => {
        if (!cancelled) setHighlighting(false)
      })
    onCleanup(() => {
      cancelled = true
    })
  })

  const totalLines = createMemo(() => rawLines().length)
  const totalHeight = createMemo(() => totalLines() * ROW_HEIGHT)

  const visibleRange = createMemo(() => {
    const start = Math.max(0, Math.floor(scrollTop() / ROW_HEIGHT) - OVERSCAN)
    const count = Math.ceil(viewportHeight() / ROW_HEIGHT) + OVERSCAN * 2
    const end = Math.min(totalLines(), start + count)
    return { start, end }
  })

  const visibleIndices = createMemo(() => {
    const { start, end } = visibleRange()
    const out: number[] = []
    for (let i = start; i < end; i++) out.push(i)
    return out
  })

  const onKeyDown = (e: KeyboardEvent) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      if (mode() === "edit" && !props.truncated && !props.saving) {
        e.preventDefault()
        void props.onSave(draft()).then(() => setDirty(false))
      }
    } else if (e.key === "Escape" && !props.saving) {
      props.onClose()
    }
  }
  window.addEventListener("keydown", onKeyDown)
  onCleanup(() => window.removeEventListener("keydown", onKeyDown))

  const handleSave = async () => {
    await props.onSave(draft())
    setDirty(false)
  }

  return (
    <Portal>
      <div
        class="fixed inset-0 z-[70] flex items-center justify-center p-4 backdrop-blur-[2px]"
        style={{ "background-color": "var(--ssh-backdrop)" }}
        onClick={(e) => {
          if (e.target === e.currentTarget && !props.saving) props.onClose()
        }}
      >
        <div class="flex h-[84vh] w-full max-w-4xl flex-col overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl">
          {/* Header */}
          <div class="flex flex-wrap items-center justify-between gap-2 border-b border-border-weak-base px-4 py-2.5">
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <span class="truncate font-mono text-xs font-medium text-v2-text-text-strong" title={props.path}>
                {props.path}
              </span>
              <Show when={dirty()}>
                <span
                  class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium"
                  style={{
                    "background-color": "var(--ssh-warning-soft)",
                    color: "var(--ssh-warning)",
                  }}
                >
                  {props.labels.fileUnsaved}
                </span>
              </Show>
              <span class="shrink-0 rounded border border-border-weak-base px-1.5 py-0.5 font-mono text-[10px] text-v2-text-text-muted">
                {detectedLang()} · {totalLines()} {props.labels.fileLines} · {formatBytes(byteSize())}
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-1.5">
              {/* Preview / Edit segmented toggle */}
              <div class="inline-flex rounded border border-border-weak-base bg-v2-background-bg-deep p-0.5 text-[11px]">
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded px-2 py-0.5 transition-colors"
                  classList={{
                    "bg-surface-base-active text-v2-text-text-strong font-medium": mode() === "preview",
                    "text-v2-text-text-muted hover:text-v2-text-text-base": mode() !== "preview",
                  }}
                  onClick={() => setMode("preview")}
                >
                  <IconCode class="size-3" />
                  {props.labels.filePreviewMode}
                </button>
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded px-2 py-0.5 transition-colors disabled:opacity-40"
                  classList={{
                    "bg-surface-base-active text-v2-text-text-strong font-medium": mode() === "edit",
                    "text-v2-text-text-muted hover:text-v2-text-text-base": mode() !== "edit",
                  }}
                  disabled={props.truncated}
                  onClick={() => setMode("edit")}
                >
                  <IconPencil class="size-3" />
                  {props.labels.fileEditMode}
                </button>
              </div>

              <button
                type="button"
                class="inline-flex items-center gap-1 rounded border border-border-weak-base px-2 py-1 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
                onClick={() => props.onCopy(draft())}
              >
                <IconCopy class="size-3" />
                {props.labels.copyContent}
              </button>

              <button
                type="button"
                class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                onClick={() => props.onClose()}
              >
                <IconX class="size-4" />
              </button>
            </div>
          </div>

          {/* Notices: Truncated / Large file performance mode */}
          <Show when={props.truncated}>
            <div
              class="border-b px-4 py-1.5 text-xs"
              style={{
                "border-color": "var(--ssh-warning-border)",
                "background-color": "var(--ssh-warning-soft)",
                color: "var(--ssh-warning)",
              }}
            >
              {props.labels.sftpTruncatedNotice}
            </div>
          </Show>

          <Show when={!props.loading && mode() === "preview" && isLargeFile() && !forceHighlight()}>
            <div
              class="flex items-center justify-between gap-2 border-b px-4 py-1.5 text-xs"
              style={{
                "border-color": "var(--ssh-info-border)",
                "background-color": "var(--ssh-info-soft)",
                color: "var(--ssh-info)",
              }}
            >
              <span>{props.labels.fileLargePerfNotice}</span>
              <Show when={canForceHighlight() && props.highlightCode}>
                <button
                  type="button"
                  class="inline-flex shrink-0 items-center gap-1 rounded border px-2 py-0.5 text-[11px] hover:opacity-85"
                  style={{ "border-color": "var(--ssh-info-border)" }}
                  onClick={() => setForceHighlight(true)}
                >
                  <IconSparkles class="size-3" />
                  {props.labels.fileForceHighlight}
                </button>
              </Show>
            </div>
          </Show>

          {/* Body */}
          <Show
            when={!props.loading}
            fallback={
              <div class="flex flex-1 items-center justify-center">
                <IconLoader2 class="size-5 animate-spin text-v2-text-text-muted" />
              </div>
            }
          >
            <Show
              when={mode() === "preview"}
              fallback={
                <textarea
                  class="min-h-0 flex-1 resize-none bg-v2-background-bg-deep p-3 font-mono text-xs leading-relaxed text-v2-text-text-strong focus:outline-none"
                  value={draft()}
                  onInput={(e) => {
                    setDraft(e.currentTarget.value)
                    setDirty(true)
                  }}
                />
              }
            >
              {/* Windowed virtualized syntax-highlighted code viewport */}
              <div
                ref={(el) => {
                  scrollEl = el
                  queueMicrotask(() => {
                    if (el.clientHeight > 0) setViewportHeight(el.clientHeight)
                  })
                }}
                class="relative min-h-0 flex-1 overflow-auto bg-v2-background-bg-deep font-mono text-xs select-text"
                onScroll={(e) => {
                  setScrollTop(e.currentTarget.scrollTop)
                  if (e.currentTarget.clientHeight > 0) setViewportHeight(e.currentTarget.clientHeight)
                }}
              >
                <Show when={highlighting()}>
                  <div class="sticky right-3 top-2 z-10 float-right mr-3 inline-flex items-center gap-1 rounded bg-v2-background-bg-base/90 px-2 py-0.5 text-[10px] text-v2-text-text-muted shadow">
                    <IconLoader2 class="size-3 animate-spin" />
                    <span>{props.labels.fileHighlighting}</span>
                  </div>
                </Show>
                <div class="relative min-w-max" style={{ height: `${Math.max(ROW_HEIGHT, totalHeight())}px` }}>
                  <div
                    class="absolute inset-x-0"
                    style={{ transform: `translateY(${visibleRange().start * ROW_HEIGHT}px)` }}
                  >
                    <For each={visibleIndices()}>
                      {(lineIdx) => {
                        const tokens = () => highlightedLines()?.[lineIdx]
                        return (
                          <div
                            class="flex items-center hover:bg-surface-base-hover/50"
                            style={{ height: `${ROW_HEIGHT}px`, "line-height": `${ROW_HEIGHT}px` }}
                          >
                            <span class="sticky left-0 w-12 shrink-0 select-none border-r border-border-weak-base/40 bg-v2-background-bg-deep pr-2.5 text-right text-[11px] text-v2-text-text-muted/70">
                              {lineIdx + 1}
                            </span>
                            <span class="whitespace-pre pl-3 pr-4 text-v2-text-text-base">
                              <Show
                                when={tokens()}
                                fallback={rawLines()[lineIdx] || " "}
                              >
                                {(lineTokens) => (
                                  <Show when={lineTokens().length > 0} fallback=" ">
                                    <For each={lineTokens()}>
                                      {(tok) => <span style={{ color: tok.color }}>{tok.text}</span>}
                                    </For>
                                  </Show>
                                )}
                              </Show>
                            </span>
                          </div>
                        )
                      }}
                    </For>
                  </div>
                </div>
              </div>
            </Show>
          </Show>

          {/* Footer */}
          <div class="flex items-center justify-between border-t border-border-weak-base px-4 py-2.5">
            <span class="text-[11px] text-v2-text-text-muted">
              <Show when={scrollEl && mode() === "preview" && highlightedLines()}>
                {detectedLang().toUpperCase()}
              </Show>
            </span>
            <div class="flex items-center gap-2">
              <button
                type="button"
                class="rounded border border-border-weak-base px-3 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
                disabled={props.saving}
                onClick={() => props.onClose()}
              >
                {props.labels.cancel}
              </button>
              <Show when={mode() === "edit" || dirty()}>
                <button
                  type="button"
                  class="inline-flex items-center gap-1.5 rounded px-3.5 py-1 text-xs font-medium hover:opacity-90 disabled:opacity-50"
                  style={{
                    "background-color": "var(--ssh-accent)",
                    color: "var(--ssh-on-accent)",
                  }}
                  disabled={props.loading || props.saving || props.truncated}
                  onClick={() => void handleSave()}
                >
                  <Show when={props.saving} fallback={<IconSave class="size-3.5" />}>
                    <IconLoader2 class="size-3.5 animate-spin" />
                  </Show>
                  {props.saving ? props.labels.saving : props.labels.save}
                </button>
              </Show>
            </div>
          </div>
        </div>
      </div>
    </Portal>
  )
}
