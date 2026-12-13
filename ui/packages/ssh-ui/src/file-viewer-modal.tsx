import { createEffect, createMemo, createSignal, onCleanup, Show } from "solid-js"
import { Portal } from "solid-js/web"
import IconCode from "~icons/lucide/code"
import IconCopy from "~icons/lucide/copy"
import IconLoader2 from "~icons/lucide/loader-2"
import IconPencil from "~icons/lucide/pencil"
import IconSave from "~icons/lucide/save"
import IconSearch from "~icons/lucide/search"
import IconSparkles from "~icons/lucide/sparkles"
import IconWrapText from "~icons/lucide/wrap-text"
import IconX from "~icons/lucide/x"
import {
  CodeMirrorEditor,
  analyzeTextMetrics,
  chunkLongLinesForPreview,
  type CodeMirrorEditorHandle,
} from "./code-editor"
import { formatBytes } from "./format"
import { type SSHLabels } from "./labels"
import { type SSHHighlightFn } from "./types"

const HARD_HIGHLIGHT_MAX_BYTES = 2 * 1024 * 1024
const HARD_HIGHLIGHT_MAX_LINE = 32_000

type FileViewerModalProps = {
  path: string
  content: string
  truncated: boolean
  loading: boolean
  saving: boolean
  labels: SSHLabels
  /** Kept for backwards compatibility; CodeMirror 6 now handles syntax highlighting incrementally. */
  highlightCode?: SSHHighlightFn
  onCopy: (text: string) => void
  onSave: (nextContent: string) => Promise<void>
  onClose: () => void
}

/**
 * CodeMirror 6 powered SFTP file viewer & editor:
 * - True vertical + horizontal viewport virtualization, built-in Ctrl+F / Ctrl+H search,
 *   incremental Lezer language grammars, word-wrap toggle, and unified Preview/Edit switching.
 * - Safe large-file & extreme-long-line protection: automatically disables grammar parsing
 *   on files > 512 KB or lines > 8,000 chars, and chunks extreme single lines (> 16,000 chars)
 *   in read-only preview so even multi-megabyte minified bundles scroll at 60fps.
 */
export function FileViewerModal(props: FileViewerModalProps) {
  const [mode, setMode] = createSignal<"preview" | "edit">("preview")
  const [draft, setDraft] = createSignal("")
  const [dirty, setDirty] = createSignal(false)
  const [forceHighlight, setForceHighlight] = createSignal(false)
  const [wordWrap, setWordWrap] = createSignal(false)
  const [detectedLang, setDetectedLang] = createSignal("text")

  let editorHandle: CodeMirrorEditorHandle | undefined

  // Sync incoming fetched content into local draft whenever path/content changes
  createEffect(() => {
    setDraft(props.content)
    setDirty(false)
    setForceHighlight(false)
    setMode("preview")
  })

  const metrics = createMemo(() => analyzeTextMetrics(draft()))
  const filename = createMemo(() => props.path.split("/").pop() || props.path)

  const perfMode = createMemo(() => metrics().isLargeOrLongLine && !forceHighlight())
  const canForceHighlight = createMemo(
    () => metrics().bytes <= HARD_HIGHLIGHT_MAX_BYTES && metrics().maxLineLength <= HARD_HIGHLIGHT_MAX_LINE,
  )

  // In read-only preview, split pathological > 16k-char single lines so Chromium never stalls shaping one huge line.
  const previewChunked = createMemo(() => mode() === "preview" && metrics().hasExtremeLongLine)
  const displayedContent = createMemo(() => (previewChunked() ? chunkLongLinesForPreview(draft()) : draft()))

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape" && !props.saving) {
      // Let CodeMirror close its search panel first if focus is inside the search bar
      const active = document.activeElement
      if (active instanceof HTMLElement && active.closest(".cm-panels")) return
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
        <div class="flex h-[86vh] w-full max-w-5xl flex-col overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl">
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
                {detectedLang()} · {metrics().lines.toLocaleString()} {props.labels.fileLines} ·{" "}
                {formatBytes(metrics().bytes)}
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

              {/* Search button */}
              <button
                type="button"
                class="inline-flex items-center gap-1 rounded border border-border-weak-base px-2 py-1 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
                title="Ctrl+F"
                onClick={() => editorHandle?.openSearch()}
              >
                <IconSearch class="size-3" />
                {props.labels.fileFind}
              </button>

              {/* Word Wrap toggle */}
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
                {props.labels.fileWordWrap}
              </button>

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

          {/* Notices: Truncated / Large file / Extreme long-line */}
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

          <Show when={!props.loading && (perfMode() || previewChunked())}>
            <div
              class="flex items-center justify-between gap-2 border-b px-4 py-1.5 text-xs"
              style={{
                "border-color": "var(--ssh-info-border)",
                "background-color": "var(--ssh-info-soft)",
                color: "var(--ssh-info)",
              }}
            >
              <span>
                {previewChunked()
                  ? props.labels.fileLongLineNotice(metrics().maxLineLength)
                  : props.labels.fileLargePerfNotice}
              </span>
              <Show when={perfMode() && canForceHighlight()}>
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

          {/* Body: CodeMirror 6 */}
          <Show
            when={!props.loading}
            fallback={
              <div class="flex flex-1 items-center justify-center bg-v2-background-bg-deep">
                <IconLoader2 class="size-5 animate-spin text-v2-text-text-muted" />
              </div>
            }
          >
            <CodeMirrorEditor
              value={displayedContent()}
              filename={filename()}
              readOnly={mode() === "preview"}
              lineWrapping={wordWrap()}
              performanceMode={perfMode()}
              onChange={(next) => {
                setDraft(next)
                setDirty(true)
              }}
              onSave={() => {
                if (!props.truncated && !props.saving) void handleSave()
              }}
              onLanguageDetected={(lang) => setDetectedLang(lang)}
              onReady={(handle) => {
                editorHandle = handle
              }}
            />
          </Show>

          {/* Footer */}
          <div class="flex items-center justify-between border-t border-border-weak-base px-4 py-2.5">
            <span class="text-[11px] text-v2-text-text-muted">
              CodeMirror 6 · {detectedLang()} · Ctrl+F {props.labels.fileFind}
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
