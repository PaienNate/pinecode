// @vitest-environment happy-dom
import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, it } from "vitest"
import { RollingNumber } from "./rolling-number"

it("updates the existing digit on the first and subsequent changes", () => {
  const [value, setValue] = createSignal(7)
  const host = document.createElement("div")
  const dispose = render(() => <RollingNumber value={value()} />, host)
  try {
    const glyph = host.querySelector('[data-slot="rolling-number-glyph"]')
    expect(glyph?.textContent).toBe("7")
    setValue(8)
    expect(glyph?.textContent).toBe("8")
    setValue(6)
    expect(glyph?.textContent).toBe("6")
    expect(host.querySelector('[data-slot="rolling-number-glyph"]')).toBe(glyph)
  } finally {
    dispose()
  }
})
