// @vitest-environment happy-dom
import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, test, vi } from "vitest"
import { Toast, toaster } from "./toast"

test("the mounted close button dismisses the current toast", () => {
  const host = document.createElement("div")
  document.body.append(host)
  const [id, setId] = createSignal(11)
  const dismiss = vi.spyOn(toaster, "dismiss").mockImplementation((value) => value)
  const dispose = render(() => <Toast toastId={id()}><Toast.CloseButton /></Toast>, host)

  try {
    const button = host.querySelector("button")!
    setId(22)
    button.click()
    expect(dismiss).toHaveBeenCalledExactlyOnceWith(22)
  } finally {
    dispose()
    dismiss.mockRestore()
    host.remove()
  }
})
