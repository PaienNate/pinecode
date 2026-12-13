import { FitAddon } from "@xterm/addon-fit"
import { SearchAddon } from "@xterm/addon-search"
import { WebLinksAddon } from "@xterm/addon-web-links"
import { Terminal as XTerm, type ITheme } from "@xterm/xterm"
import { createEffect, createSignal, onCleanup, onMount, Show } from "solid-js"
import IconChevronDown from "~icons/lucide/chevron-down"
import IconChevronUp from "~icons/lucide/chevron-up"
import IconRefreshCw from "~icons/lucide/refresh-cw"
import IconX from "~icons/lucide/x"
import { type SSHLabels } from "./labels"
import { type SSHMetrics } from "./types"

export type SSHTerminalHandle = {
  focus(): void
  clear(): void
  reconnect(): void
  toggleSearch(): void
}

type SSHTerminalProps = {
  shellId: string
  wsURL: string
  active: boolean
  monitorEnabled: boolean
  labels: SSHLabels
  onCWD?: (cwd: string) => void
  onMetrics?: (metrics: SSHMetrics) => void
  onExit?: (code: number) => void
  onRef?: (handle: SSHTerminalHandle) => void
}

type ConnState = "connecting" | "connected" | "disconnected" | "exited"

function readTheme(host: HTMLElement): { theme: ITheme; fontFamily: string } {
  const styles = getComputedStyle(host)
  const rootStyles = getComputedStyle(document.documentElement)
  const bg =
    styles.getPropertyValue("--v2-background-bg-deep").trim() ||
    styles.getPropertyValue("--v2-background-bg-base").trim() ||
    rootStyles.getPropertyValue("--background-base").trim() ||
    "#111317"
  const fg =
    styles.getPropertyValue("--v2-text-text-base").trim() ||
    rootStyles.getPropertyValue("--text-base").trim() ||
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

export function SSHTerminal(props: SSHTerminalProps) {
  const [connState, setConnState] = createSignal<ConnState>("connecting")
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
  let resizeTimer: ReturnType<typeof setTimeout> | undefined
  let pingTimer: ReturnType<typeof setInterval> | undefined
  let lastCols = 0
  let lastRows = 0

  const encoder = new TextEncoder()

  const sendJSON = (payload: Record<string, unknown>) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload))
    }
  }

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
    sendJSON({ type: "resize", cols, rows })
  }

  const scheduleFit = (force = false) => {
    clearTimeout(resizeTimer)
    resizeTimer = setTimeout(() => sendResize(force), 40)
  }

  const closeSocket = () => {
    clearInterval(pingTimer)
    pingTimer = undefined
    if (ws) {
      const cur = ws
      ws = undefined
      cur.onopen = null
      cur.onmessage = null
      cur.onerror = null
      cur.onclose = null
      try {
        cur.close()
      } catch {
        // ignore close race
      }
    }
  }

  const syncMonitor = () => {
    const enabled = props.active && props.monitorEnabled && connState() === "connected"
    sendJSON({ type: "monitor", enabled })
  }

  const connect = () => {
    if (disposed) return
    closeSocket()
    setConnState("connecting")

    const socket = new WebSocket(props.wsURL)
    socket.binaryType = "arraybuffer"
    ws = socket

    socket.onopen = () => {
      if (ws !== socket || disposed) return
      setConnState("connected")
      scheduleFit(true)
      sendJSON({ type: "monitor", enabled: props.active && props.monitorEnabled })
      clearInterval(pingTimer)
      pingTimer = setInterval(() => {
        if (ws === socket && socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "ping" }))
        }
      }, 25000)
    }

    socket.onmessage = (event) => {
      if (ws !== socket || disposed) return
      if (event.data instanceof ArrayBuffer) {
        term?.write(new Uint8Array(event.data))
        return
      }
      if (typeof event.data !== "string") return
      try {
        const msg = JSON.parse(event.data) as {
          type?: string
          cwd?: string
          code?: number
          data?: SSHMetrics
        }
        switch (msg.type) {
          case "ready":
            if (msg.cwd) props.onCWD?.(msg.cwd)
            scheduleFit(true)
            break
          case "cwd":
            if (msg.cwd) props.onCWD?.(msg.cwd)
            break
          case "metrics":
            if (msg.data) props.onMetrics?.(msg.data)
            break
          case "exit":
            setExitCode(typeof msg.code === "number" ? msg.code : 0)
            setConnState("exited")
            props.onExit?.(typeof msg.code === "number" ? msg.code : 0)
            break
        }
      } catch {
        // ignore malformed control frames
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
      if (connState() !== "exited") setConnState("disconnected")
    }
  }

  onMount(() => {
    if (!container) return
    const { theme, fontFamily } = readTheme(container)
    const xterm = new XTerm({
      cursorBlink: true,
      fontSize: 13,
      lineHeight: 1.25,
      fontFamily,
      theme,
      scrollback: 5000,
      allowProposedApi: true,
    })
    const fit = new FitAddon()
    const search = new SearchAddon()
    xterm.loadAddon(fit)
    xterm.loadAddon(search)
    xterm.loadAddon(new WebLinksAddon())
    xterm.open(container)

    term = xterm
    fitAddon = fit
    searchAddon = search

    xterm.onData((data) => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(encoder.encode(data))
      }
    })

    xterm.onBinary((data) => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        const bytes = new Uint8Array(data.length)
        for (let i = 0; i < data.length; i++) bytes[i] = data.charCodeAt(i) & 0xff
        ws.send(bytes)
      }
    })

    const ro = new ResizeObserver(() => {
      if (props.active) scheduleFit(false)
    })
    ro.observe(container)

    props.onRef?.({
      focus: () => term?.focus(),
      clear: () => term?.clear(),
      reconnect: () => connect(),
      toggleSearch: () => {
        setSearchOpen((prev) => {
          const next = !prev
          if (next) queueMicrotask(() => searchInput?.focus())
          else term?.focus()
          return next
        })
      },
    })

    connect()

    onCleanup(() => {
      disposed = true
      ro.disconnect()
      clearTimeout(resizeTimer)
      closeSocket()
      xterm.dispose()
    })
  })

  createEffect(() => {
    const active = props.active
    const mon = props.monitorEnabled
    const state = connState()
    if (active) {
      scheduleFit(true)
      queueMicrotask(() => term?.focus())
    }
    if (state === "connected") {
      sendJSON({ type: "monitor", enabled: active && mon })
    }
  })

  const runSearch = (forward: boolean) => {
    const q = searchQuery()
    if (!q || !searchAddon) return
    if (forward) searchAddon.findNext(q)
    else searchAddon.findPrevious(q)
  }

  return (
    <div class="relative flex min-h-0 flex-1 flex-col bg-v2-background-bg-deep">
      <Show when={searchOpen()}>
        <div class="absolute right-3 top-2 z-20 flex items-center gap-1 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 shadow-lg">
          <input
            ref={searchInput}
            type="text"
            class="w-44 bg-transparent text-xs text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:outline-none"
            placeholder={props.labels.searchPlaceholder}
            value={searchQuery()}
            onInput={(e) => {
              setSearchQuery(e.currentTarget.value)
              if (e.currentTarget.value) searchAddon?.findNext(e.currentTarget.value)
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault()
                runSearch(!e.shiftKey)
              } else if (e.key === "Escape") {
                setSearchOpen(false)
                term?.focus()
              }
            }}
          />
          <button
            type="button"
            class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            onClick={() => runSearch(false)}
          >
            <IconChevronUp class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            onClick={() => runSearch(true)}
          >
            <IconChevronDown class="size-3.5" />
          </button>
          <button
            type="button"
            class="rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            onClick={() => {
              setSearchOpen(false)
              term?.focus()
            }}
          >
            <IconX class="size-3.5" />
          </button>
        </div>
      </Show>

      <Show when={connState() === "disconnected" || connState() === "exited"}>
        <div
          class="flex items-center justify-between border-b px-3 py-1 text-xs"
          style={{
            "border-color": "var(--ssh-warning-border)",
            "background-color": "var(--ssh-warning-soft)",
            color: "var(--ssh-warning)",
          }}
        >
          <span>
            {connState() === "exited" ? props.labels.exited(exitCode() ?? 0) : props.labels.disconnected}
          </span>
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] hover:opacity-85"
            style={{ "border-color": "var(--ssh-warning-border)" }}
            onClick={() => connect()}
          >
            <IconRefreshCw class="size-3" />
            {props.labels.reconnect}
          </button>
        </div>
      </Show>

      <div
        ref={container}
        class="min-h-0 flex-1 overflow-hidden p-1.5"
        onClick={() => {
          syncMonitor()
          term?.focus()
        }}
      />
    </div>
  )
}
