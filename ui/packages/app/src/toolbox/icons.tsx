import { Match, onCleanup, onMount, Switch } from "solid-js"

export type ToolboxKind = "ssh" | "redis" | "mqtt"

const FAVICON_SVG: Record<ToolboxKind, string> = {
  ssh: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#0f766e"/><rect x="4" y="6" width="24" height="20" rx="3" fill="none" stroke="#ffffff" stroke-width="2"/><path d="M9.5 12.5 14 16l-4.5 3.5M16 19.5h6.5" fill="none" stroke="#ffffff" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  redis: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#dc382d"/><ellipse cx="16" cy="10" rx="9" ry="3.4" fill="none" stroke="#ffffff" stroke-width="2"/><path d="M7 10v6c0 1.9 4 3.4 9 3.4s9-1.5 9-3.4v-6M7 16v6c0 1.9 4 3.4 9 3.4s9-1.5 9-3.4v-6" fill="none" stroke="#ffffff" stroke-width="2"/></svg>`,
  mqtt: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#4f46e5"/><circle cx="10.5" cy="21.5" r="2.6" fill="#ffffff"/><path d="M10.5 14.5a7 7 0 0 1 7 7M10.5 9a12.5 12.5 0 0 1 12.5 12.5" fill="none" stroke="#ffffff" stroke-width="2.3" stroke-linecap="round"/></svg>`,
}

export function useToolboxFavicon(kind: ToolboxKind) {
  onMount(() => {
    if (typeof document === "undefined") return
    const existing = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    const prevHref = existing?.getAttribute("href") ?? null
    const link = existing ?? document.createElement("link")
    if (!existing) {
      link.rel = "icon"
      document.head.appendChild(link)
    }
    link.type = "image/svg+xml"
    link.href = `data:image/svg+xml,${encodeURIComponent(FAVICON_SVG[kind])}`

    onCleanup(() => {
      if (prevHref !== null) {
        link.setAttribute("href", prevHref)
      } else if (!existing) {
        link.remove()
      }
    })
  })
}

export function ToolboxToolIcon(props: { kind: ToolboxKind; size?: "sm" | "md" }) {
  const boxClass = () => (props.size === "sm" ? "h-5 w-5 rounded" : "h-7 w-7 rounded-lg")
  const svgClass = () => (props.size === "sm" ? "h-3.5 w-3.5" : "h-4 w-4")

  return (
    <Switch>
      <Match when={props.kind === "ssh"}>
        <span
          class={`inline-flex shrink-0 items-center justify-center border border-v2-state-border-success bg-v2-state-bg-success text-v2-state-fg-success ${boxClass()}`}
          aria-hidden="true"
        >
          <svg class={svgClass()} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
            <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
            <path stroke-linecap="round" stroke-linejoin="round" d="m7.5 10 3.2 2.5-3.2 2.5M12.5 15h4" />
          </svg>
        </span>
      </Match>
      <Match when={props.kind === "redis"}>
        <span
          class={`inline-flex shrink-0 items-center justify-center border border-v2-state-border-danger bg-v2-state-bg-danger text-v2-state-fg-danger ${boxClass()}`}
          aria-hidden="true"
        >
          <svg class={svgClass()} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
            <ellipse cx="12" cy="6.5" rx="7.5" ry="2.8" />
            <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 6.5v5.2c0 1.55 3.36 2.8 7.5 2.8s7.5-1.25 7.5-2.8V6.5" />
            <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 11.7v5.3c0 1.55 3.36 2.8 7.5 2.8s7.5-1.25 7.5-2.8v-5.3" />
          </svg>
        </span>
      </Match>
      <Match when={props.kind === "mqtt"}>
        <span
          class={`inline-flex shrink-0 items-center justify-center border border-v2-state-border-info bg-v2-state-bg-info text-v2-state-fg-info ${boxClass()}`}
          aria-hidden="true"
        >
          <svg class={svgClass()} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="7.5" cy="16.5" r="1.8" fill="currentColor" stroke="none" />
            <path stroke-linecap="round" d="M7.5 11a5.5 5.5 0 0 1 5.5 5.5M7.5 6.5a10 10 0 0 1 10 10" />
          </svg>
        </span>
      </Match>
    </Switch>
  )
}
