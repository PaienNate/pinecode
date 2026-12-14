import { createEffect, createSignal, onCleanup } from "solid-js"
import { useTheme } from "@opencode/ui/theme/context"
import { useLanguage } from "@/runtime/i18n/language"

const BRIDGE_STYLE_ID = "pinecode-theme-bridge"

type EmbeddedWindow = Window & {
  globalChangeTheme?: (theme: "dark" | "light") => void
  globalChangeLang?: (lang: "cn" | "en") => void
}

function readHostThemeVars() {
  if (typeof window === "undefined") {
    return {
      bgBase: "#141416",
      bgDeep: "#0e0e10",
      bgLayer: "#1b1b1f",
      border: "rgba(255,255,255,0.1)",
      textBase: "#e4e4e7",
      textMuted: "#a1a1aa",
      fontSans: "system-ui, -apple-system, sans-serif",
      fontMono: "ui-monospace, SFMono-Regular, monospace",
    }
  }
  const style = getComputedStyle(document.documentElement)
  const pick = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback
  return {
    bgBase: pick("--v2-background-bg-base", "#141416"),
    bgDeep: pick("--v2-background-bg-deep", "#0e0e10"),
    bgLayer: pick("--v2-background-bg-layer-01", "#1b1b1f"),
    border: pick("--v2-border-border-base", "rgba(128,128,128,0.22)"),
    textBase: pick("--v2-text-text-base", "#e4e4e7"),
    textMuted: pick("--v2-text-text-muted", "#a1a1aa"),
    fontSans: pick("--font-family-sans", "system-ui, -apple-system, sans-serif"),
    fontMono: pick("--font-family-mono", "ui-monospace, SFMono-Regular, monospace"),
  }
}

function buildBridgeCSS(mode: "dark" | "light"): string {
  const v = readHostThemeVars()
  return `
:root {
  color-scheme: ${mode};
}
html, body, #app {
  background: ${v.bgBase} !important;
  color: ${v.textBase} !important;
  font-family: ${v.fontSans} !important;
}
.aside-outer-container,
.el-aside,
.sidebar,
.left-panel,
.connection-panel {
  background: ${v.bgDeep} !important;
  border-color: ${v.border} !important;
}
.connections-detail .connections-topbar,
.connections-detail .messages-area,
.connections-detail .connections-footer,
.subscriptions-card,
.connection-form-view,
.settings-body,
.about-view .about-card,
.empty-page__card {
  background: ${v.bgLayer} !important;
  border-color: ${v.border} !important;
}
.el-main,
.el-container,
.el-tabs__content,
.el-card,
.el-table,
.el-table tr,
.el-table th.el-table__cell {
  background-color: ${v.bgBase} !important;
  color: ${v.textBase} !important;
  border-color: ${v.border} !important;
}
.el-tabs--border-card,
.el-tabs--border-card > .el-tabs__header,
.el-dialog,
.el-drawer,
.el-popover,
.el-dropdown-menu,
.el-select-dropdown {
  background-color: ${v.bgLayer} !important;
  border-color: ${v.border} !important;
  color: ${v.textBase} !important;
}
code, pre, .CodeMirror, .monaco-editor, .cli-content {
  font-family: ${v.fontMono} !important;
}
::-webkit-scrollbar {
  width: 6px;
  height: 6px;
}
::-webkit-scrollbar-thumb {
  background: ${v.border};
  border-radius: 3px;
}
::-webkit-scrollbar-track {
  background: transparent;
}
`
}

export function EmbeddedVueFrame(props: {
  src: string
  title: string
  reloadKey?: number
}) {
  const theme = useTheme()
  const language = useLanguage()
  const [loaded, setLoaded] = createSignal(false)
  let iframeRef: HTMLIFrameElement | undefined

  const resolvedMode = (): "dark" | "light" => (theme.mode() === "light" ? "light" : "dark")
  const resolvedLang = (): "cn" | "en" => (language.locale().startsWith("zh") ? "cn" : "en")

  const syncStorage = () => {
    try {
      window.localStorage.setItem("theme", resolvedMode())
      window.localStorage.setItem("lang", resolvedLang())
    } catch {
      // Ignore storage failures in restricted contexts.
    }
  }

  const syncIframeAppearance = () => {
    syncStorage()
    const frame = iframeRef
    if (!frame) return
    try {
      const win: EmbeddedWindow | null = frame.contentWindow
      const doc = frame.contentDocument
      if (!win || !doc) return
      const mode = resolvedMode()
      const lang = resolvedLang()
      if (typeof win.globalChangeTheme === "function") {
        win.globalChangeTheme(mode)
      }
      if (typeof win.globalChangeLang === "function") {
        win.globalChangeLang(lang)
      }
      if (doc.head) {
        let styleEl = doc.getElementById(BRIDGE_STYLE_ID)
        if (!styleEl) {
          styleEl = doc.createElement("style")
          styleEl.id = BRIDGE_STYLE_ID
          doc.head.appendChild(styleEl)
        }
        styleEl.textContent = buildBridgeCSS(mode)
      }
    } catch {
      // Same-origin guard: ignore transient errors during navigation.
    }
  }

  // Sync localStorage before the iframe loads so the embedded Vue SPA boots
  // directly into PineCode's active theme and locale without flashing.
  createEffect(() => {
    void theme.mode()
    void theme.themeId()
    void language.locale()
    syncIframeAppearance()
  })

  createEffect(() => {
    const key = props.reloadKey
    if (key === undefined || key <= 0) return
    syncStorage()
    if (iframeRef) {
      setLoaded(false)
      try {
        iframeRef.contentWindow?.location.reload()
      } catch {
        iframeRef.src = props.src
      }
    }
  })

  // Keep synced if PineCode switches theme CSS variables asynchronously.
  createEffect(() => {
    if (typeof MutationObserver === "undefined") return
    const obs = new MutationObserver(() => syncIframeAppearance())
    obs.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "style", "data-theme"] })
    onCleanup(() => obs.disconnect())
  })

  syncStorage()

  return (
    <div class="relative flex min-h-0 flex-1 flex-col bg-v2-background-bg-base">
      <iframe
        ref={(el) => {
          iframeRef = el
        }}
        src={props.src}
        title={props.title}
        class="h-full w-full flex-1 border-0 bg-v2-background-bg-base transition-opacity duration-150"
        classList={{ "opacity-0": !loaded(), "opacity-100": loaded() }}
        onLoad={() => {
          syncIframeAppearance()
          // Re-apply after Vue mounts its own <link id="theme-link"> on first tick.
          window.setTimeout(() => {
            syncIframeAppearance()
            setLoaded(true)
          }, 60)
        }}
      />
    </div>
  )
}
