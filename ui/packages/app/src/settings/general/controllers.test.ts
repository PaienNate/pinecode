import { describe, expect, test, vi } from "vitest"
import { createRoot } from "solid-js"
import { createShellOptions, createSoundPreviewController, resolveShellHostOS } from "./behavior"

describe("settings controllers", () => {
  test("normalizes shell names and preserves an unavailable configured shell", () => {
    expect(
      createShellOptions({
        shells: [
          { path: "/data/shell/busybox", name: "BusyBox (Portable)", acceptable: true, portable: true },
          { path: "/bin/bash", name: "bash", acceptable: true },
          { path: "/opt/bash", name: "bash", acceptable: false },
          { path: "/bin/zsh", name: "zsh", acceptable: true },
        ],
        current: "fish",
      }),
    ).toEqual([
      { id: "auto", value: "", name: "", path: "", terminalOnly: false, portable: false },
      {
        id: "/data/shell/busybox",
        value: "BusyBox (Portable)",
        name: "BusyBox (Portable)",
        path: "/data/shell/busybox",
        terminalOnly: false,
        portable: true,
      },
      { id: "/bin/bash", value: "/bin/bash", name: "/bin/bash", path: "/bin/bash", terminalOnly: false, portable: false },
      { id: "/opt/bash", value: "/opt/bash", name: "/opt/bash", path: "/opt/bash", terminalOnly: true, portable: false },
      { id: "/bin/zsh", value: "zsh", name: "zsh", path: "/bin/zsh", terminalOnly: false, portable: false },
      { id: "fish", value: "fish", name: "fish", path: "fish", terminalOnly: false, portable: false },
    ])
  })

  test("debounces previews and stops owned audio on disposal", async () => {
    vi.useFakeTimers()

    try {
      const played: string[] = []
      const stopped: string[] = []

      const owned = createRoot((dispose) => ({
        dispose,
        preview: createSoundPreviewController(async (id) => {
          played.push(id ?? "")

          return () => stopped.push(id ?? "")
        }),
      }))

      owned.preview.play("first")
      vi.advanceTimersByTime(99)
      expect(played).toEqual([])

      owned.preview.play("second")
      await vi.advanceTimersByTimeAsync(100)
      expect(played).toEqual(["second"])

      owned.dispose()
      expect(stopped).toEqual(["second"])
    } finally {
      vi.useRealTimers()
    }
  })

  test("resolves shell host OS from server info with path fallback", () => {
    expect(resolveShellHostOS("windows", [])).toBe("windows")
    expect(resolveShellHostOS("darwin", [])).toBe("darwin")
    expect(resolveShellHostOS("linux", [])).toBe("linux")
    expect(
      resolveShellHostOS(undefined, [{ path: "C:\\Program Files\\Git\\bin\\bash.exe", name: "Git Bash", acceptable: true }]),
    ).toBe("windows")
    expect(resolveShellHostOS(undefined, [{ path: "/bin/bash", name: "bash", acceptable: true }])).toBe("linux")
  })
})
