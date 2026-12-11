import { describe, expect, test } from "vitest"
import { canProbePath, createDirectoryExistsCache } from "./exists-cache"

describe("canProbePath", () => {
  test("rejects virtual URL routes and Windows drive paths on POSIX servers", () => {
    const root = "/home/pinenut/GolandProjects/pinecode"
    const home = "/home/pinenut"

    expect(canProbePath("/v3/models", root, home)).toBe(false)
    expect(canProbePath("/v2/chat/completions", root, home)).toBe(false)
    expect(canProbePath("/api/statistics/overview", root, home)).toBe(false)
    expect(canProbePath("/api/provider/acp/foo", root, home)).toBe(false)
    expect(canProbePath("/debug/pprof/heap", root, home)).toBe(false)
    expect(canProbePath("C:/Users/me/file.txt", root, home)).toBe(false)
    expect(canProbePath("//host/share/file.txt", root, home)).toBe(false)
    expect(canProbePath("/", root, home)).toBe(false)
  })

  test("allows workspace-relative paths and real POSIX filesystem paths", () => {
    const root = "/custom-mount/project"
    const home = "/home/pinenut"

    expect(canProbePath("api/contractimpl/files.go", root, home)).toBe(true)
    expect(canProbePath("README.md", root, home)).toBe(true)
    expect(canProbePath("/home/pinenut/notes.md", root, home)).toBe(true)
    expect(canProbePath("/tmp/test.log", root, home)).toBe(true)
    expect(canProbePath("/opt/pinecode/config.yaml", root, home)).toBe(true)
    expect(canProbePath("/custom-mount/other/a.ts", root, home)).toBe(true)
  })

  test("rejects POSIX root paths and allows drive paths on Windows servers", () => {
    const root = "C:\\Users\\me\\repo"
    const home = "C:\\Users\\me"

    expect(canProbePath("/api/session", root, home)).toBe(false)
    expect(canProbePath("/v2/chat/completions", root, home)).toBe(false)
    expect(canProbePath("C:/Users/me/notes.md", root, home)).toBe(true)
    expect(canProbePath("D:/work/app.ts", root, home)).toBe(true)
    expect(canProbePath("src/index.ts", root, home)).toBe(true)
  })
})

describe("createDirectoryExistsCache", () => {
  test("deduplicates concurrent probes and caches positive and negative directory listings", async () => {
    let clock = 1_000
    let calls = 0
    const cache = createDirectoryExistsCache({
      now: () => clock,
      ttlMs: 30_000,
      list: async (dir) => {
        calls += 1
        if (dir === "/opt/pinecode/data/") throw new Error("400")
        return new Set(["a.ts", "b.ts"])
      },
    })

    const [a, b, c] = await Promise.all([
      cache.hasFile("src/", "a.ts"),
      cache.hasFile("src/", "b.ts"),
      cache.hasFile("src/", "missing.ts"),
    ])
    expect([a, b, c]).toEqual([true, true, false])
    expect(calls).toBe(1)

    // Subsequent call within TTL uses cache.
    clock += 10_000
    expect(await cache.hasFile("src/", "a.ts")).toBe(true)
    expect(calls).toBe(1)

    // Errors are cached negatively too so failing dirs are not hammered.
    expect(await cache.hasFile("/opt/pinecode/data/", "db")).toBe(false)
    expect(await cache.hasFile("/opt/pinecode/data/", "other")).toBe(false)
    expect(calls).toBe(2)

    // After TTL expires, re-queries.
    clock += 31_000
    expect(await cache.hasFile("src/", "a.ts")).toBe(true)
    expect(calls).toBe(3)

    // Invalidation clears cached directory immediately.
    cache.invalidate("src")
    expect(await cache.hasFile("src/", "a.ts")).toBe(true)
    expect(calls).toBe(4)
  })
})
