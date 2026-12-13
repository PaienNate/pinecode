import { createEffect, createMemo, createSignal, For, onCleanup, Show } from "solid-js"
import type { JSX } from "solid-js"
import { Button } from "@opencode/ui/button"
import { usePlugin, type MountedSession } from "@opencode/plugin/gui"
import { isCanvasHTML, parseBoard, type CanvasNode } from "./board"

const proto = "coddy-canvas/1"
type FrameData = { url: string; stamp: string; token: string; gen: number }

function LiveFrame(props: { session: MountedSession; file: string; node: CanvasNode }) {
  const ctx = usePlugin()
  const [frame, setFrame] = createSignal<FrameData>()
  const [error, setError] = createSignal(false)
  let element: HTMLIFrameElement | undefined
  createEffect(() => {
    const session = props.session, file = props.file, id = props.node.id
    const api = session.server.client.session.canvas
    const controller = new AbortController()
    let active: FrameData | undefined
    let loaded = false, title = "", gen = 0
    let console: { level: string; message: string }[] = []
    let last = 0
    let timer: ReturnType<typeof setTimeout> | undefined
    const report = (data: FrameData, closed = false) => api.report({ sessionID: session.id, token: data.token, stamp: data.stamp, loaded, title, console, closed }).catch(() => undefined)
    function poll() {
      void api.frame({ sessionID: session.id, file, frame: id, token: active?.token }, { signal: controller.signal }).then((data) => {
        if (controller.signal.aborted) return
        const url = new URL(data.url, session.server.url)
        if (url.origin !== new URL(session.server.url).origin || !url.pathname.startsWith("/api/canvas/frame/")) throw new Error("Invalid frame URL")
        if (!active || active.url !== url.href || active.stamp !== data.stamp) {
          if (active) void report(active, true)
          loaded = false; title = ""; console = []
          active = { url: url.href, token: url.pathname.split("/")[4], stamp: data.stamp, gen: ++gen }
          setFrame(active)
        } else {
          if (loaded) void report(active)
        }
        setError(false)
      }).catch(() => { if (!controller.signal.aborted) setError(true) }).finally(() => {
        if (!controller.signal.aborted) timer = setTimeout(poll, 4000)
      })
    }
    // The frame posts these shapes; every field is checked before use.
    type FrameMessage = {
      proto?: unknown
      gen?: unknown
      frame?: unknown
      type?: unknown
      title?: unknown
      message?: unknown
      level?: unknown
    }
    const receive = (event: MessageEvent<FrameMessage | null>) => {
      if (!active || event.origin !== "null" || event.source !== element?.contentWindow) return
      const value = event.data
      if (!value || value.proto !== proto) return
      if (value.type === "ready") {
        element?.contentWindow?.postMessage({ proto, type: "hello", gen: active.gen, frame: id }, "*")
        return
      }
      if (value.gen !== active.gen || value.frame !== id) return
      if (value.type === "loaded" && !loaded) { loaded = true; title = typeof value.title === "string" ? value.title.slice(0, 300) : ""; void report(active) }
      if (value.type === "leaving") { loaded = false; void report(active, true) }
      if (value.type === "console" && typeof value.message === "string" && typeof value.level === "string") {
        console = [...console.slice(-19), { level: value.level.slice(0, 16), message: value.message.slice(0, 1000) }]
        if (Date.now() - last >= 500) { last = Date.now(); void report(active) }
      }
    }
    window.addEventListener("message", receive)
    poll()
    onCleanup(() => {
      controller.abort(); clearTimeout(timer); window.removeEventListener("message", receive)
      if (active) void report(active, true)
    })
  })
  return <Show when={frame()} keyed fallback={<span class="p-2">{ctx.t(error() ? "canvas.frameError" : "common.loading")}</span>}>{(data) =>
    <iframe ref={element} class="block h-full w-full border-0 bg-[#ffffff]" src={data.url} title={props.node.file} sandbox="allow-scripts allow-forms allow-modals" referrerPolicy="no-referrer" />
  }</Show>
}

export default function CanvasView(props: { session: MountedSession; file: string; source: string; code: JSX.Element; active: boolean }) {
  const ctx = usePlugin()
  const [showCode, setShowCode] = createSignal(false)
  const [camera, setCamera] = createSignal({ x: 16, y: 16, zoom: .65 })
  let viewport!: HTMLDivElement
  let pointer: { id: number; x: number; y: number } | undefined
  const board = createMemo(() => { try { return parseBoard(props.source) } catch { return undefined } })
  const nodes = createMemo(() => new Map(board()?.nodes.map((node) => [node.id, node])))
  const live = createMemo(() => new Set(board()?.nodes.filter((n) => n.type === "file" && isCanvasHTML(n.file)).slice(0, 24).map((n) => n.id)))
  const scale = (factor: number) => setCamera((cam) => ({ ...cam, zoom: Math.max(.1, Math.min(2, cam.zoom * factor)) }))
  function fit() {
    const items = board()?.nodes
    if (!items?.length || !viewport) return
    const minX = Math.min(...items.map(n => n.x)), minY = Math.min(...items.map(n => n.y))
    const width = Math.max(...items.map(n => n.x + n.width)) - minX, height = Math.max(...items.map(n => n.y + n.height)) - minY
    const zoom = Math.max(.05, Math.min(1, (viewport.clientWidth - 32) / width, (viewport.clientHeight - 32) / height))
    setCamera({ zoom, x: 16 - minX * zoom, y: 16 - minY * zoom })
  }
  const point = (id: string) => { const n = nodes().get(id); return n ? [n.x + n.width / 2, n.y + n.height / 2] as const : [0, 0] as const }
  return <div class="flex min-h-0 flex-1 flex-col">
    <header class="flex shrink-0 flex-wrap items-center gap-2 border-b border-border-weak-base px-2 py-1">
      <Button size="small" onClick={() => setShowCode((value) => !value)}>{ctx.t(showCode() ? "canvas.preview" : "view.viewSource")}</Button>
      <Show when={!showCode()}>
        <Button size="small" onClick={() => scale(1 / 1.25)}>−</Button><Button size="small" onClick={fit}>{ctx.t("canvas.fit")}</Button><Button size="small" onClick={() => scale(1.25)}>+</Button>
      </Show>
    </header>
    <Show when={!showCode()} fallback={props.code}>
      <div ref={viewport} class="relative min-h-0 flex-1 touch-none overflow-hidden bg-v2-background-bg-deep" tabIndex={0} aria-label={ctx.t("canvas.preview")}
        onWheel={(e) => { if (e.target === viewport) scale(e.deltaY < 0 ? 1.12 : 1 / 1.12) }}
        onKeyDown={(e) => { if (e.key === "+") scale(1.25); else if (e.key === "-") scale(1 / 1.25); else if (e.key === "0") fit() }}
        onPointerDown={(e) => {
          if (e.target !== viewport) return
          pointer = { id: e.pointerId, x: e.clientX, y: e.clientY }; viewport.setPointerCapture(e.pointerId)
        }}
        onPointerMove={(e) => {
          if (!pointer || pointer.id !== e.pointerId) return
          const dx = e.clientX - pointer.x, dy = e.clientY - pointer.y
          setCamera(c => ({ ...c, x: c.x + dx, y: c.y + dy }))
          pointer = { id: e.pointerId, x: e.clientX, y: e.clientY }
        }} onLostPointerCapture={() => { pointer = undefined }}>
        <Show when={board()} fallback={<p class="p-3" role="alert">{ctx.t("canvas.invalid")}</p>}>
          {(value) => <div class="pointer-events-none absolute left-0 top-0 origin-top-left" style={{ transform: `translate(${camera().x}px,${camera().y}px) scale(${camera().zoom})` }}>
            <svg class="absolute h-px w-px overflow-visible" aria-hidden="true">
              <For each={value().edges}>{(edge) => { const a = () => point(edge.fromNode), b = () => point(edge.toNode); return <g><line x1={a()[0]} y1={a()[1]} x2={b()[0]} y2={b()[1]} stroke="currentColor" stroke-width="2" /><Show when={edge.label}><text x={(a()[0] + b()[0]) / 2} y={(a()[1] + b()[1]) / 2} fill="currentColor">{edge.label}</text></Show></g> }}</For>
            </svg>
            <For each={value().nodes}>{(node) => <div data-canvas-node={node.id} class="absolute flex flex-col overflow-hidden rounded-md border border-border-weak-base" classList={{ "pointer-events-auto bg-v2-background-bg-base": node.type !== "group" }} style={{ left: `${node.x}px`, top: `${node.y}px`, width: `${node.width}px`, height: `${node.height}px` }}>
              <Show when={props.active && live().has(node.id)} fallback={<div class="overflow-auto whitespace-pre-wrap p-2" data-scrollable>{node.text ?? node.label ?? node.url ?? node.file}</div>}>
                <LiveFrame session={props.session} file={props.file} node={node} />
              </Show>
            </div>}</For>
          </div>}
        </Show>
      </div>
    </Show>
  </div>
}
