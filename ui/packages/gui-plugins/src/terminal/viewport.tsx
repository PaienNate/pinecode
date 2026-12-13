import { FitAddon } from "@xterm/addon-fit"
import { SearchAddon } from "@xterm/addon-search"
import { WebLinksAddon } from "@xterm/addon-web-links"
import { Terminal as XTerm, type ITheme } from "@xterm/xterm"
import { IconButton } from "@opencode/ui/icon-button"
import { Tooltip } from "@opencode/ui/tooltip"
import { usePlugin } from "@opencode/plugin/gui"
import { createEffect, createSignal, onCleanup, onMount, Show, untrack } from "solid-js"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronUp from "~icons/lucide/chevron-up"
import IconX from "~icons/lucide/x"
import { terminalWSURL } from "./ws-url"

export type TerminalViewportHandle = {
  clear(): void
  focus(): void
  reconnect(): void
  toggleSearch(): void
}

export type TerminalViewportLabels = {
  searchPlaceholder: string
  searchPrevious: string
  searchNext: string
  close: string
  disconnected: string
  reconnect: string
  exited: (code: string) => string
}

type TerminalViewportProps = {
  terminalID: string
  serverURL: string
  active: boolean
  visible: boolean
  labels?: TerminalViewportLabels
  onTitle?: (title: string) => void
  onExit?: (code: number) => void
  onRef?: (handle: TerminalViewportHandle) => void
}

type ConnectionState = "connecting" | "connected" | "disconnected" | "exited"

function readTheme(host: HTMLElement): { theme: ITheme; fontFamily: string } {
  const styles = getComputedStyle(host)
  const rootStyles = getComputedStyle(document.documentElement)
  const bg =
    styles.getPropertyValue("--v2-background-bg-base").trim() ||
    rootStyles.getPropertyValue("--background-base").trim() ||
    styles.backgroundColor ||
    "#111317"
  const fg =
    styles.getPropertyValue("--v2-text-text-base").trim() ||
    rootStyles.getPropertyValue("--text-base").trim() ||
    styles.color ||
    "#e5e7eb"
  const accent =
    styles.getPropertyValue("--v2-text-accent-base").trim() ||
    rootStyles.getPropertyValue("--text-accent-base").trim() ||
    "#60a5fa"
  const fontFamily =
    rootStyles.getPropertyValue("--font-family-terminal").trim() ||
    rootStyles.getPropertyValue("--font-family-mono").trim() ||
    styles.fontFamily ||
    "monospace"

  return {
    fontFamily,
    theme: {
      background: bg,
      foreground: fg,
      cursor: accent,
      cursorAccent: bg,
      selectionBackground: "rgba(96, 165, 250, 0.28)",
    },
  }
}

export function TerminalViewport(props: TerminalViewportProps) {
  const pluginCtx = untrack(() => (props.labels ? undefined : usePlugin()))
  const label = {
    searchPlaceholder: () => props.labels?.searchPlaceholder ?? pluginCtx!.t("searchPlaceholder"),
    searchPrevious: () => props.labels?.searchPrevious ?? pluginCtx!.t("searchPrevious"),
    searchNext: () => props.labels?.searchNext ?? pluginCtx!.t("searchNext"),
    close: () => props.labels?.close ?? pluginCtx!.t("close"),
    disconnected: () => props.labels?.disconnected ?? pluginCtx!.t("disconnected"),
    reconnect: () => props.labels?.reconnect ?? pluginCtx!.t("reconnect"),
    exited: (code: string) => (props.labels ? props.labels.exited(code) : pluginCtx!.t("exited", { code })),
  }
  const [connState, setConnState] = createSignal<ConnectionState>("connecting")
  const [exitCode, setExitCode] = createSignal<number | undefined>(undefined)
  const [searchOpen, setSearchOpen] = createSignal(false)
  const [searchQuery, setSearchQuery] = createSignal("")

  let container: HTMLDivElement | undefined
  let searchInput: HTMLInputElement | undefined
  let term: XTerm | undefined
  let fitAddon: FitAddon | undefined
  let searchAddon: SearchAddon | undefined
  let ws: WebSocket | undefined
  let disposed = false
  let reconnectTimer: ReturnType<typeof setTimeout> | undefined
  let resizeTimer: ReturnType<typeof setTimeout> | undefined
  let pingTimer: ReturnType<typeof setInterval> | undefined
  let lastCols = 0
  let lastRows = 0

  const encoder = new TextEncoder()

  const sendResize = (force = false) => {
    if (!term || !fitAddon || !container || container.clientWidth === 0 || container.clientHeight === 0) return
    try {
      fitAddon.fit()
    } catch {
      return
    }
    const cols = term.cols
    const rows = term.rows
    if (cols <= 0 || rows <= 0) return
    if (!force && cols === lastCols && rows === lastRows) return
    lastCols = cols
    lastRows = rows
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: "resize", cols, rows }))
    }
  }

  const scheduleFit = (force = false) => {
    clearTimeout(resizeTimer)
    resizeTimer = setTimeout(() => sendResize(force), 40)
  }

  const closeSocket = () => {
    clearInterval(pingTimer)
    pingTimer = undefined
    clearTimeout(reconnectTimer)
    reconnectTimer = undefined
    if (ws) {
      const current = ws
      ws = undefined
      current.onopen = null
      current.onmessage = null
      current.onerror = null
      current.onclose = null
      try {
        current.close()
      } catch {
        // ignore close race
      }
    }
  }

  const connect = () => {
    if (disposed) return
    closeSocket()
    setConnState("connecting")

    const socket = new WebSocket(terminalWSURL(props.serverURL, props.terminalID))
    socket.binaryType = "arraybuffer"
    ws = socket

    socket.onopen = () => {
      if (ws !== socket || disposed) return
      setConnState("connected")
      scheduleFit(true)
      clearInterval(pingTimer)
      pingTimer = setInterval(() => {
        if (ws === socket && socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "ping" }))
        }
      }, 25_000)
    }

    socket.onmessage = (event) => {
      if (ws !== socket || disposed || !term) return
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data))
        return
      }
      if (typeof event.data !== "string") return
      try {
        const msg = JSON.parse(event.data) as { type?: string; title?: string; code?: number; status?: string }
        if (msg.type === "ready") {
          if (msg.status === "exited" || msg.status === "closed") {
            setConnState("exited")
            setExitCode(msg.code ?? 0)
          }
          scheduleFit(true)
        } else if (msg.type === "title" && msg.title) {
          props.onTitle?.(msg.title)
        } else if (msg.type === "exit") {
          const code = typeof msg.code === "number" ? msg.code : 0
          setExitCode(code)
          setConnState("exited")
          props.onExit?.(code)
        }
      } catch {
        // ignore malformed control frame
      }
    }

    socket.onerror = () => {
      if (ws !== socket || disposed) return
      if (connState() !== "exited") setConnState("disconnected")
    }

    socket.onclose = () => {
      if (ws !== socket || disposed) return
      clearInterval(pingTimer)
      pingTimer = undefined
      if (connState() === "exited") return
      setConnState("disconnected")
      reconnectTimer = setTimeout(() => {
        if (!disposed && connState() === "disconnected") connect()
      }, 2500)
    }
  }

  const runSearch = (direction: "next" | "prev") => {
    const q = searchQuery()
    if (!q || !searchAddon) return
    if (direction === "next") searchAddon.findNext(q)
    else searchAddon.findPrevious(q)
  }

  onMount(() => {
    if (!container) return
    const { theme, fontFamily } = readTheme(container)
    const xterm = new XTerm({
      cursorBlink: true,
      fontSize: 13,
      lineHeight: 1.25,
      fontFamily,
      scrollback: 5000,
      allowProposedApi: true,
      theme,
    })
    const fit = new FitAddon()
    const search = new SearchAddon()
    const links = new WebLinksAddon()
    xterm.loadAddon(fit)
    xterm.loadAddon(search)
    xterm.loadAddon(links)
    xterm.open(container)

    xterm.attachCustomKeyEventHandler((ev) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "f" && ev.type === "keydown") {
        ev.preventDefault()
        setSearchOpen(true)
        setTimeout(() => searchInput?.focus(), 0)
        return false
      }
      return true
    })

    const dataSub = xterm.onData((data) => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(encoder.encode(data))
      }
    })
    const binarySub = xterm.onBinary((data) => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        const bytes = new Uint8Array(data.length)
        for (let i = 0; i < data.length; i++) bytes[i] = data.charCodeAt(i) & 0xff
        ws.send(bytes)
      }
    })

    term = xterm
    fitAddon = fit
    searchAddon = search

    const resizeObserver = new ResizeObserver(() => {
      if (props.active && props.visible) scheduleFit(false)
    })
    resizeObserver.observe(container)

    const themeObserver = new MutationObserver(() => {
      if (!container || !term) return
      const next = readTheme(container)
      term.options.theme = next.theme
      term.options.fontFamily = next.fontFamily
    })
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme", "style"] })

    props.onRef?.({
      clear: () => term?.clear(),
      focus: () => term?.focus(),
      reconnect: () => connect(),
      toggleSearch: () => {
        setSearchOpen((prev) => {
          const next = !prev
          if (next) setTimeout(() => searchInput?.focus(), 0)
          else term?.focus()
          return next
        })
      },
    })

    connect()

    onCleanup(() => {
      disposed = true
      clearTimeout(resizeTimer)
      closeSocket()
      resizeObserver.disconnect()
      themeObserver.disconnect()
      dataSub.dispose()
      binarySub.dispose()
      xterm.dispose()
      term = undefined
      fitAddon = undefined
      searchAddon = undefined
    })
  })

  createEffect(() => {
    if (props.active && props.visible) {
      scheduleFit(false)
      setTimeout(() => term?.focus(), 20)
    }
  })

  return (
    <div class="relative flex flex-1 min-h-0 flex-col" classList={{ hidden: !props.active }}>
      <Show when={searchOpen()}>
        <div class="flex items-center gap-1.5 border-b border-v2-border-border-base bg-v2-background-bg-base px-2.5 py-1">
          <input
            ref={searchInput}
            type="text"
            value={searchQuery()}
            placeholder={label.searchPlaceholder()}
            class="h-6 flex-1 rounded border border-v2-border-border-base bg-v2-background-bg-base px-2 text-12-regular text-v2-text-text-base outline-none focus:border-border-interactive-base"
            onInput={(e) => {
              setSearchQuery(e.currentTarget.value)
              runSearch("next")
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault()
                runSearch(e.shiftKey ? "prev" : "next")
              } else if (e.key === "Escape") {
                setSearchOpen(false)
                term?.focus()
              }
            }}
          />
          <Tooltip value={label.searchPrevious()} placement="bottom">
            <IconButton
              icon={<IconChevronUp class="size-3.5" />}
              variant="ghost"
              size="small"
              aria-label={label.searchPrevious()}
              onClick={() => runSearch("prev")}
            />
          </Tooltip>
          <Tooltip value={label.searchNext()} placement="bottom">
            <IconButton
              icon={<IconChevronDown class="size-3.5" />}
              variant="ghost"
              size="small"
              aria-label={label.searchNext()}
              onClick={() => runSearch("next")}
            />
          </Tooltip>
          <IconButton
            icon={<IconX class="size-3.5" />}
            variant="ghost"
            size="small"
            aria-label={label.close()}
            onClick={() => {
              setSearchOpen(false)
              term?.focus()
            }}
          />
        </div>
      </Show>

      <Show when={connState() === "disconnected" || connState() === "exited"}>
        <div class="flex items-center justify-between gap-2 border-b border-v2-border-border-base bg-v2-background-bg-base/80 px-3 py-1 text-11-regular text-v2-text-text-muted">
          <span>
            {connState() === "exited"
              ? label.exited(String(exitCode() ?? 0))
              : label.disconnected()}
          </span>
          <Show when={connState() === "disconnected"}>
            <button
              type="button"
              class="rounded border border-v2-border-border-base px-2 py-0.5 text-11-medium text-v2-text-text-base hover:bg-v2-overlay-simple-overlay-hover"
              onClick={() => connect()}
            >
              {label.reconnect()}
            </button>
          </Show>
        </div>
      </Show>

      <div ref={container} class="pinecode-terminal-viewport" />
    </div>
  )
}
