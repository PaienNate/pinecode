import { describe, expect, test } from "vitest"
import type { OpenCodeEvent } from "@opencode/client/promise"
import { invalidateFromWatcher } from "./watcher"

type FilesystemEvent = Extract<OpenCodeEvent, { type: "filesystem.changed" }>

const filesystemEvent = (file: string, event: FilesystemEvent["data"]["event"]): FilesystemEvent => ({
  id: `evt_${file}`,
  created: 1,
  type: "filesystem.changed",
  data: { file, event },
}) as unknown as FilesystemEvent

describe("file watcher invalidation", () => {
  test("reloads open files and refreshes loaded parent on add", () => {
    const loads: string[] = []
    const refresh: string[] = []
    invalidateFromWatcher(filesystemEvent("src/new.ts", "add"), {
      normalize: (input) => input,
      hasFile: (path) => path === "src/new.ts",
      loadFile: (path) => loads.push(path),
      node: () => undefined,
      isDirLoaded: (path) => path === "src",
      refreshDir: (path) => refresh.push(path),
    })

    expect(loads).toEqual(["src/new.ts"])
    expect(refresh).toEqual(["src"])
  })

  test("reloads files that are open in tabs", () => {
    const loads: string[] = []

    invalidateFromWatcher(filesystemEvent("src/open.ts", "change"), {
      normalize: (input) => input,
      hasFile: () => false,
      isOpen: (path) => path === "src/open.ts",
      loadFile: (path) => loads.push(path),
      node: () => ({
        path: "src/open.ts",
        type: "file",
        name: "open.ts",
        absolute: "/repo/src/open.ts",
        ignored: false,
      }),
      isDirLoaded: () => false,
      refreshDir: () => {},
    })

    expect(loads).toEqual(["src/open.ts"])
  })

  test("refreshes only changed loaded directory nodes", () => {
    const refresh: string[] = []

    invalidateFromWatcher(filesystemEvent("src", "change"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => ({ path: "src", type: "directory", name: "src", absolute: "/repo/src", ignored: false }),
      isDirLoaded: (path) => path === "src",
      refreshDir: (path) => refresh.push(path),
    })

    invalidateFromWatcher(filesystemEvent("src/file.ts", "change"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => ({
        path: "src/file.ts",
        type: "file",
        name: "file.ts",
        absolute: "/repo/src/file.ts",
        ignored: false,
      }),
      isDirLoaded: () => true,
      refreshDir: (path) => refresh.push(path),
    })

    expect(refresh).toEqual(["src"])
  })

  test("refreshes the parent of a Windows path", () => {
    const refresh: string[] = []

    invalidateFromWatcher(filesystemEvent("src\\sub\\new.ts", "add"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => undefined,
      isDirLoaded: (path) => path === "src/sub",
      refreshDir: (path) => refresh.push(path),
    })

    expect(refresh).toEqual(["src/sub"])
  })

  test.each([".git/index.lock", ".git\\index.lock"])("ignores git watcher update %p", (file) => {
    const refresh: string[] = []

    invalidateFromWatcher(filesystemEvent(file, "change"), {
      normalize: (input) => input,
      hasFile: () => true,
      loadFile: () => {
        throw new Error("should not load")
      },
      node: () => undefined,
      isDirLoaded: () => true,
      refreshDir: (path) => refresh.push(path),
    })

    expect(refresh).toEqual([])
  })

  test("refreshes workspace root when a file is created at root or root changes", () => {
    const refresh: string[] = []

    invalidateFromWatcher(filesystemEvent("newfile.txt", "add"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => undefined,
      isDirLoaded: (path) => path === "",
      refreshDir: (path) => refresh.push(path),
    })

    invalidateFromWatcher(filesystemEvent(".", "change"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => undefined,
      isDirLoaded: (path) => path === "",
      refreshDir: (path) => refresh.push(path),
    })

    expect(refresh).toEqual(["", ""])
  })

  test("refreshes loaded ancestor when a file is created inside a brand-new folder", () => {
    const refresh: string[] = []

    invalidateFromWatcher(filesystemEvent("brandnew/sub/a.ts", "add"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: () => undefined,
      isDirLoaded: (path) => path === "",
      refreshDir: (path) => refresh.push(path),
    })

    // Already-known collapsed directory should not trigger a root refresh.
    invalidateFromWatcher(filesystemEvent("existing/sub/b.ts", "add"), {
      normalize: (input) => input,
      hasFile: () => false,
      loadFile: () => {},
      node: (path) =>
        path === "existing"
          ? { path: "existing", type: "directory", name: "existing", absolute: "/repo/existing", ignored: false }
          : undefined,
      isDirLoaded: (path) => path === "",
      refreshDir: (path) => refresh.push(path),
    })

    expect(refresh).toEqual([""])
  })
})
