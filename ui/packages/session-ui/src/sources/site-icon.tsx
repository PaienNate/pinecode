import { createMemo, createSignal, Show } from "solid-js"
import type { SiteIconMode } from "./experiment"

// The project avatar colours, so a site's tile reads like the rest of the app's letter tiles in light and dark.
const colors = ["orange", "yellow", "cyan", "green", "red", "pink", "blue", "purple"]

// Hosts whose favicon failed this session, so every later tile for them shows its letter at once.
const failed = new Set<string>()

/** A site's letter tile, or with `site` its own favicon over the tile, falling back to the letter if that fails. */
export function SiteIcon(props: { site: string; host: string; mode: SiteIconMode }) {
  const request = createMemo(() => {
    if (props.mode !== "site") return undefined
    const host = props.host
    const [state, setState] = createSignal<"loading" | "loaded" | "failed">(failed.has(host) ? "failed" : "loading")
    return {
      host,
      state,
      load: () => setState("loaded"),
      fail: () => {
        failed.add(host)
        setState("failed")
      },
    }
  })
  const favicon = () => {
    const current = request()
    return current && current.state() !== "failed" ? current : undefined
  }

  return (
    <span
      data-component="site-icon"
      data-state={favicon()?.state()}
      aria-hidden="true"
      style={{
        "--site-icon-bg": `var(--v2-avatar-bg-${colors[hash(props.site) % colors.length]})`,
      }}
    >
      <Show when={favicon()} keyed fallback={letter(props.site)}>
        {(image) => (
          <img
            data-slot="site-icon-image"
            src={`https://${image.host}/favicon.ico`}
            alt=""
            draggable={false}
            referrerPolicy="no-referrer"
            onLoad={(event) => event.currentTarget.naturalWidth > 0 ? image.load() : image.fail()}
            onError={() => image.fail()}
          />
        )}
      </Show>
    </span>
  )
}

function letter(site: string) {
  return Array.from(site)[0]?.toUpperCase() ?? ""
}

// FNV-1a, so a site keeps its colour everywhere it shows.
function hash(value: string) {
  return Array.from(value).reduce((sum, char) => Math.imul(sum ^ char.codePointAt(0)!, 16777619) >>> 0, 2166136261)
}
