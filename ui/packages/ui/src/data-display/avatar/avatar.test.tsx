// @vitest-environment happy-dom
import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, it } from "vitest"
import { Avatar } from "./avatar"

it("switches between the fallback and the latest image on the mounted avatar", () => {
  const [source, setSource] = createSignal<string>()
  const host = document.createElement("div")
  const dispose = render(() => <Avatar fallback="Alice" background="red" src={source()} />, host)
  try {
    const avatar = host.firstElementChild as HTMLElement
    expect(avatar.textContent).toBe("A")
    setSource("first.png")
    expect(avatar.hasAttribute("data-has-image")).toBe(true)
    expect(avatar.querySelector("img")?.getAttribute("src")).toBe("first.png")
    setSource("second.png")
    expect(avatar.querySelector("img")?.getAttribute("src")).toBe("second.png")
    setSource(undefined)
    expect(avatar.querySelector("img")).toBeNull()
    expect(avatar.hasAttribute("data-has-image")).toBe(false)
    expect(avatar.textContent).toBe("A")
    expect(avatar.style.getPropertyValue("--avatar-bg")).toBe("red")
  } finally {
    dispose()
  }
})
