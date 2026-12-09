import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, test } from "vitest"
import type { SiteIconMode } from "./experiment"
import { SiteIcon } from "./site-icon"

test("a failed favicon falls back only for its own host", () => {
  const [hostname, setHostname] = createSignal("broken.example")
  const host = document.createElement("div")
  const dispose = render(() => <SiteIcon site={hostname()} host={hostname()} mode="site" />, host)
  try {
    host.querySelector("img")!.dispatchEvent(new Event("error"))
    expect(host.textContent).toBe("B")
    setHostname("healthy.example")
    expect(host.querySelector("img")?.getAttribute("src")).toBe("https://healthy.example/favicon.ico")
    setHostname("broken.example")
    expect(host.querySelector("img")).toBeNull()
    expect(host.textContent).toBe("B")
  } finally {
    dispose()
  }
})

test("toggling mode resets image loading state while loading keeps the mounted image", () => {
  const [mode, setMode] = createSignal<SiteIconMode>("site")
  const host = document.createElement("div")
  const dispose = render(() => <SiteIcon site="Reload" host="reload.example" mode={mode()} />, host)
  try {
    const icon = host.querySelector('[data-component="site-icon"]')!
    const img = host.querySelector("img")!
    expect(icon.getAttribute("data-state")).toBe("loading")
    Object.defineProperty(img, "naturalWidth", { value: 16, configurable: true })
    img.dispatchEvent(new Event("load"))
    expect(icon.getAttribute("data-state")).toBe("loaded")
    expect(host.querySelector("img")).toBe(img)

    setMode("letters")
    expect(host.querySelector("img")).toBeNull()
    expect(icon.hasAttribute("data-state")).toBe(false)

    setMode("site")
    expect(icon.getAttribute("data-state")).toBe("loading")
    expect(host.querySelector("img")).not.toBeNull()
  } finally {
    dispose()
  }
})
