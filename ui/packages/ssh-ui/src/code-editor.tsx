import { createEffect, onCleanup, onMount } from "solid-js"
import { Compartment, EditorState, type Extension } from "@codemirror/state"
import {
  EditorView,
  crosshairCursor,
  drawSelection,
  dropCursor,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
  rectangularSelection,
} from "@codemirror/view"
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands"
import {
  LanguageDescription,
  bracketMatching,
  defaultHighlightStyle,
  foldGutter,
  foldKeymap,
  indentOnInput,
  syntaxHighlighting,
} from "@codemirror/language"
import { languages } from "@codemirror/language-data"
import { openSearchPanel, search, searchKeymap } from "@codemirror/search"
import { oneDarkHighlightStyle } from "@codemirror/theme-one-dark"

export const CM_LARGE_BYTES = 512 * 1024
export const CM_LONG_LINE_CHARS = 8_000
export const CM_EXTREME_LINE_CHARS = 16_000
export const CM_PREVIEW_CHUNK_CHARS = 4_000

export type TextMetrics = {
  lines: number
  bytes: number
  maxLineLength: number
  isLargeOrLongLine: boolean
  hasExtremeLongLine: boolean
}

/**
 * Single-pass O(N) metrics scan (no regex, no intermediate array allocations)
 * so analyzing even multi-megabyte files takes < 2ms.
 */
export function analyzeTextMetrics(text: string): TextMetrics {
  let lines = 1
  let maxLineLength = 0
  let lineStart = 0
  const len = text.length
  for (let i = 0; i < len; i++) {
    if (text.charCodeAt(i) === 10) {
      const lineLen = i - lineStart
      if (lineLen > maxLineLength) maxLineLength = lineLen
      lines++
      lineStart = i + 1
    }
  }
  const lastLen = len - lineStart
  if (lastLen > maxLineLength) maxLineLength = lastLen

  // Fast UTF-8 byte estimate for huge strings without allocating a full Uint8Array
  const bytes = len > 256 * 1024 ? len : new TextEncoder().encode(text).length
  const isLargeOrLongLine = bytes > CM_LARGE_BYTES || maxLineLength > CM_LONG_LINE_CHARS
  const hasExtremeLongLine = maxLineLength > CM_EXTREME_LINE_CHARS
  return { lines, bytes, maxLineLength, isLargeOrLongLine, hasExtremeLongLine }
}

/**
 * Splits extreme single lines (e.g. 500KB minified JS/JSON on 1 line) into
 * display chunks for read-only preview so CodeMirror's vertical viewport
 * virtualization only shapes the visible slice instead of choking Chromium's
 * text layout engine on a single million-character DOM node.
 */
export function chunkLongLinesForPreview(text: string, chunkSize = CM_PREVIEW_CHUNK_CHARS): string {
  const out: string[] = []
  let start = 0
  const len = text.length
  while (start <= len) {
    let nl = text.indexOf("\n", start)
    const isLast = nl === -1
    if (isLast) nl = len
    const lineLen = nl - start
    if (lineLen <= chunkSize) {
      out.push(text.slice(start, nl))
    } else {
      for (let pos = start; pos < nl; pos += chunkSize) {
        out.push(text.slice(pos, Math.min(nl, pos + chunkSize)))
      }
    }
    if (isLast) break
    start = nl + 1
  }
  return out.join("\n")
}

const FILENAME_LANGUAGE_ALIAS: Record<string, string> = {
  dockerfile: "Dockerfile",
  makefile: "Makefile",
  gnumakefile: "Makefile",
  caddyfile: "Nginx",
  ".bashrc": "Shell",
  ".zshrc": "Shell",
  ".profile": "Shell",
  ".bash_profile": "Shell",
  ".env": "Properties",
  ".gitignore": "Properties",
  ".dockerignore": "Properties",
}

const EXT_LANGUAGE_ALIAS: Record<string, string> = {
  conf: "Nginx",
  service: "Properties",
  socket: "Properties",
  timer: "Properties",
  ini: "Properties",
  cfg: "Properties",
  env: "Properties",
  zsh: "Shell",
  bash: "Shell",
  sh: "Shell",
}

function matchLanguage(filename: string): LanguageDescription | null {
  const trimmed = filename.trim()
  if (!trimmed) return null
  const base = trimmed.split("/").pop() || trimmed
  const lower = base.toLowerCase()

  const exactAlias = FILENAME_LANGUAGE_ALIAS[lower]
  if (exactAlias) {
    const found = LanguageDescription.matchLanguageName(languages, exactAlias, true)
    if (found) return found
  }

  const direct = LanguageDescription.matchFilename(languages, base)
  if (direct) return direct

  const dot = lower.lastIndexOf(".")
  if (dot >= 0) {
    const ext = lower.slice(dot + 1)
    const extAlias = EXT_LANGUAGE_ALIAS[ext]
    if (extAlias) {
      const found = LanguageDescription.matchLanguageName(languages, extAlias, true)
      if (found) return found
    }
  }
  return null
}

function detectDarkScheme(): boolean {
  if (typeof document === "undefined") return true
  const attr = document.documentElement.getAttribute("data-color-scheme")
  if (attr === "dark") return true
  if (attr === "light") return false
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? true
}

function buildBaseTheme(dark: boolean): Extension {
  return [
    EditorView.theme(
      {
        "&": {
          height: "100%",
          width: "100%",
          fontSize: "12.5px",
          backgroundColor: "var(--v2-background-bg-deep, #0d1117)",
          color: "var(--v2-text-text-base, #e2e8f0)",
        },
        ".cm-scroller": {
          fontFamily: "var(--font-family-mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace)",
          lineHeight: "1.55",
          overflow: "auto",
        },
        ".cm-content": {
          padding: "8px 0",
          caretColor: "var(--ssh-accent-text, #38bdf8)",
        },
        ".cm-gutters": {
          backgroundColor: "var(--v2-background-bg-deep, #0d1117)",
          color: "var(--v2-text-text-muted, #64748b)",
          borderRight: "1px solid var(--border-weak-base, rgba(148, 163, 184, 0.16))",
          userSelect: "none",
        },
        ".cm-lineNumbers .cm-gutterElement": {
          padding: "0 10px 0 12px",
          minWidth: "42px",
        },
        ".cm-activeLine": {
          backgroundColor: dark ? "rgba(148, 163, 184, 0.08)" : "rgba(15, 23, 42, 0.045)",
        },
        ".cm-activeLineGutter": {
          backgroundColor: dark ? "rgba(148, 163, 184, 0.12)" : "rgba(15, 23, 42, 0.07)",
          color: "var(--v2-text-text-strong, #f8fafc)",
        },
        ".cm-selectionBackground, &.cm-focused .cm-selectionBackground, ::selection": {
          backgroundColor: dark ? "rgba(56, 189, 248, 0.25) !important" : "rgba(37, 99, 235, 0.2) !important",
        },
        ".cm-cursor, .cm-dropCursor": {
          borderLeftColor: "var(--ssh-accent-text, #38bdf8)",
        },
        ".cm-panels": {
          backgroundColor: "var(--v2-background-bg-base, #161b22)",
          color: "var(--v2-text-text-base, #e2e8f0)",
          borderBottom: "1px solid var(--border-weak-base, rgba(148, 163, 184, 0.18))",
        },
        ".cm-search": {
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          gap: "6px",
          padding: "6px 10px",
          fontSize: "12px",
        },
        ".cm-textfield": {
          backgroundColor: "var(--v2-background-bg-deep, #0d1117)",
          color: "var(--v2-text-text-strong, #f8fafc)",
          border: "1px solid var(--border-weak-base, rgba(148, 163, 184, 0.25))",
          borderRadius: "4px",
          padding: "2px 6px",
          outline: "none",
        },
        ".cm-textfield:focus": {
          borderColor: "var(--ssh-accent, #2563eb)",
        },
        ".cm-button": {
          backgroundImage: "none",
          backgroundColor: "var(--v2-background-bg-deep, #0d1117)",
          color: "var(--v2-text-text-base, #e2e8f0)",
          border: "1px solid var(--border-weak-base, rgba(148, 163, 184, 0.25))",
          borderRadius: "4px",
          padding: "2px 8px",
          cursor: "pointer",
        },
        ".cm-button:hover": {
          backgroundColor: "var(--surface-base-hover, rgba(148, 163, 184, 0.16))",
        },
        ".cm-panel.cm-search [name=close]": {
          color: "var(--v2-text-text-muted, #94a3b8)",
          cursor: "pointer",
        },
        ".cm-searchMatch": {
          backgroundColor: "rgba(250, 204, 21, 0.28)",
          outline: "1px solid rgba(250, 204, 21, 0.55)",
        },
        ".cm-searchMatch.cm-searchMatch-selected": {
          backgroundColor: "rgba(249, 115, 22, 0.45)",
        },
      },
      { dark },
    ),
    syntaxHighlighting(dark ? oneDarkHighlightStyle : defaultHighlightStyle, { fallback: true }),
  ]
}

export type CodeMirrorEditorHandle = {
  openSearch: () => void
  focus: () => void
}

export type CodeMirrorEditorProps = {
  value: string
  filename?: string
  readOnly?: boolean
  lineWrapping?: boolean
  /** Disable grammar parsing and folding (recommended for huge/long-line files). */
  performanceMode?: boolean
  class?: string
  onChange?: (next: string) => void
  onSave?: () => void
  onLanguageDetected?: (lang: string) => void
  onReady?: (handle: CodeMirrorEditorHandle) => void
}

export function CodeMirrorEditor(props: CodeMirrorEditorProps) {
  let hostEl: HTMLDivElement | undefined
  let view: EditorView | undefined
  let applyingExternal = false

  const readOnlyComp = new Compartment()
  const wrapComp = new Compartment()
  const langComp = new Compartment()
  const themeComp = new Compartment()
  const extrasComp = new Compartment()

  const readOnlyExt = (ro: boolean): Extension => [
    EditorState.readOnly.of(ro),
    EditorView.editable.of(!ro),
  ]

  const extrasExt = (perfMode: boolean): Extension =>
    perfMode ? [] : [foldGutter(), bracketMatching(), indentOnInput()]

  onMount(() => {
    if (!hostEl) return

    const state = EditorState.create({
      doc: props.value,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightActiveLine(),
        history(),
        drawSelection(),
        dropCursor(),
        rectangularSelection(),
        crosshairCursor(),
        search({ top: true }),
        keymap.of([
          {
            key: "Mod-s",
            run: () => {
              if (!props.readOnly && props.onSave) {
                props.onSave()
                return true
              }
              return false
            },
          },
          ...defaultKeymap,
          ...historyKeymap,
          ...searchKeymap,
          ...foldKeymap,
          indentWithTab,
        ]),
        readOnlyComp.of(readOnlyExt(!!props.readOnly)),
        wrapComp.of(props.lineWrapping ? EditorView.lineWrapping : []),
        extrasComp.of(extrasExt(!!props.performanceMode)),
        langComp.of([]),
        themeComp.of(buildBaseTheme(detectDarkScheme())),
        EditorView.updateListener.of((update) => {
          if (update.docChanged && !applyingExternal && !props.readOnly) {
            props.onChange?.(update.state.doc.toString())
          }
        }),
      ],
    })

    view = new EditorView({ state, parent: hostEl })
    props.onReady?.({
      openSearch: () => {
        if (!view) return
        openSearchPanel(view)
        view.focus()
      },
      focus: () => view?.focus(),
    })

    // React to PineCode dark/light scheme changes live
    const observer = new MutationObserver(() => {
      if (!view) return
      view.dispatch({
        effects: themeComp.reconfigure(buildBaseTheme(detectDarkScheme())),
      })
    })
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-color-scheme"] })

    onCleanup(() => {
      observer.disconnect()
      view?.destroy()
      view = undefined
    })
  })

  // Sync external document updates without clobbering user typing
  createEffect(() => {
    const next = props.value
    if (!view) return
    const current = view.state.doc.toString()
    if (next === current) return
    applyingExternal = true
    try {
      view.dispatch({
        changes: { from: 0, to: current.length, insert: next },
      })
    } finally {
      applyingExternal = false
    }
  })

  // Reconfigure readOnly / editable seamlessly (preserves scroll position & undo history)
  createEffect(() => {
    const ro = !!props.readOnly
    if (!view) return
    view.dispatch({ effects: readOnlyComp.reconfigure(readOnlyExt(ro)) })
  })

  // Reconfigure line wrapping
  createEffect(() => {
    const wrap = !!props.lineWrapping
    if (!view) return
    view.dispatch({ effects: wrapComp.reconfigure(wrap ? EditorView.lineWrapping : []) })
  })

  // Reconfigure fold/bracket extras
  createEffect(() => {
    const perf = !!props.performanceMode
    if (!view) return
    view.dispatch({ effects: extrasComp.reconfigure(extrasExt(perf)) })
  })

  // Lazy-load language grammar when filename changes or performanceMode toggles
  createEffect(() => {
    const filename = props.filename ?? ""
    const perf = !!props.performanceMode
    if (!view) return

    if (perf) {
      view.dispatch({ effects: langComp.reconfigure([]) })
      props.onLanguageDetected?.("text")
      return
    }

    const desc = matchLanguage(filename)
    if (!desc) {
      view.dispatch({ effects: langComp.reconfigure([]) })
      props.onLanguageDetected?.("text")
      return
    }

    let cancelled = false
    props.onLanguageDetected?.(desc.name)
    void desc
      .load()
      .then((support) => {
        if (cancelled || !view) return
        view.dispatch({ effects: langComp.reconfigure(support) })
      })
      .catch(() => {
        if (!cancelled && view) view.dispatch({ effects: langComp.reconfigure([]) })
      })

    onCleanup(() => {
      cancelled = true
    })
  })

  return <div ref={hostEl} class={`min-h-0 flex-1 overflow-hidden ${props.class ?? ""}`} />
}
