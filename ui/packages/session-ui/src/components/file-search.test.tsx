import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, it, vi } from "vitest"
import { FileSearchBar } from "./file-search"

it("uses the current search callbacks without remounting the bar", () => {
  const handlers = () => ({ onKeyDown: vi.fn(), onPrev: vi.fn(), onNext: vi.fn(), onClose: vi.fn() })
  const before = handlers()
  const after = handlers()
  const [active, setActive] = createSignal(before)
  let input!: HTMLInputElement
  const dispose = render(() => <FileSearchBar {...active()} pos={{ top: 0, right: 0 }} query="a" index={0} count={2}
    setInput={(el) => { input = el }} onInput={() => {}} />, document.createElement("div"))
  try {
    const buttons = input.parentElement!.querySelectorAll("button")
    expect(buttons).toHaveLength(3)
    setActive(after)
    const key = new KeyboardEvent("keydown", { key: "Enter", bubbles: true })
    input.dispatchEvent(key)
    buttons.forEach((button) => button.click())
    expect(after.onKeyDown).toHaveBeenCalledWith(key)
    for (const fn of Object.values(after)) expect(fn).toHaveBeenCalledTimes(1)
    for (const fn of Object.values(before)) expect(fn).not.toHaveBeenCalled()
  } finally {
    dispose()
  }
})
