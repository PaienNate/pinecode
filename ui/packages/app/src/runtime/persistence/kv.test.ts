import { afterEach, beforeEach, describe, expect, test, vi } from "vitest"
import { flushRemote, hydrateRemote, isSyncedKey, remoteDelete, remoteSet, resetRemoteForTests } from "./kv"

const PENDING_KEY = "opencode.kv.pending.v1"
const OWNER_KEY = "opencode.kv.owner"
const MIGRATED_KEY = "opencode.kv.migrated.v1"

type Request = { url: URL; method: string; body?: unknown }

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

function mockFetch(list: { scope?: string; items?: Array<{ key: string; value: string }>; status?: number } = {}) {
  const requests: Request[] = []
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url
    const url = new URL(raw, "http://localhost")
    const method = init?.method ?? "GET"
    const body = typeof init?.body === "string" ? (JSON.parse(init.body) as unknown) : undefined
    requests.push({ url, method, body })
    if (method === "GET") {
      if (list.status && list.status !== 200) return jsonResponse({ message: "error" }, list.status)
      return jsonResponse({
        data: list.items ?? [],
        cursor: {},
        scope: list.scope ?? "u1",
      })
    }
    if (url.pathname.endsWith("/delete")) {
      const payload = body as { keys?: unknown }
      return jsonResponse({ data: { deleted: Array.isArray(payload?.keys) ? payload.keys.length : 0 } })
    }
    return jsonResponse({ data: { written: 0 } })
  })
  vi.stubGlobal("fetch", fn)
  return { fn, requests }
}

describe("kv persistence sync", () => {
  beforeEach(() => {
    localStorage.clear()
    resetRemoteForTests()
  })

  afterEach(() => {
    resetRemoteForTests()
    vi.unstubAllGlobals()
  })

  test("syncs only UI namespaces", () => {
    expect(isSyncedKey("settings.v3")).toBe(true)
    expect(isSyncedKey("opencode.global.dat:layout")).toBe(true)
    expect(isSyncedKey("opencode.window.browser.dat:tabs")).toBe(true)
    expect(isSyncedKey("opencode.workspace.abc.dat:workspace:vcs")).toBe(false)
    expect(isSyncedKey("opencode.draft.abc.dat:draft:prompt")).toBe(false)
    expect(isSyncedKey(PENDING_KEY)).toBe(false)
  })

  test("first hydrate uploads local state missing remotely and applies remote values", async () => {
    localStorage.setItem("settings.v3", '{"theme":"local"}')
    localStorage.setItem("opencode.global.dat:layout", '{"sessionTabs":{}}')
    const { requests } = mockFetch({
      scope: "u1",
      items: [{ key: "opencode.global.dat:language", value: '{"locale":"zh"}' }],
    })

    await hydrateRemote()

    const put = requests.find((request) => request.method === "PUT")
    expect(put?.body).toEqual({
      items: [
        { key: "settings.v3", value: '{"theme":"local"}' },
        { key: "opencode.global.dat:layout", value: '{"sessionTabs":{}}' },
      ],
    })
    expect(localStorage.getItem("opencode.global.dat:language")).toBe('{"locale":"zh"}')
    expect(localStorage.getItem(MIGRATED_KEY)).toBe("1")
    expect(localStorage.getItem(OWNER_KEY)).toBe("u1")
  })

  test("after migration the server snapshot wins and deletes stale local keys", async () => {
    localStorage.setItem(MIGRATED_KEY, "1")
    localStorage.setItem(OWNER_KEY, "u1")
    localStorage.setItem("settings.v3", '{"theme":"stale"}')
    localStorage.setItem("opencode.global.dat:stale", '"gone"')
    const { requests } = mockFetch({
      scope: "u1",
      items: [{ key: "settings.v3", value: '{"theme":"remote"}' }],
    })

    await hydrateRemote()

    expect(localStorage.getItem("settings.v3")).toBe('{"theme":"remote"}')
    expect(localStorage.getItem("opencode.global.dat:stale")).toBeNull()
    expect(requests.some((request) => request.method === "PUT")).toBe(false)
  })

  test("replays pending writes after applying the remote snapshot", async () => {
    localStorage.setItem(PENDING_KEY, JSON.stringify({ "settings.v3": { op: "set", value: "pending" } }))
    const { requests } = mockFetch({
      scope: "u1",
      items: [{ key: "settings.v3", value: "remote" }],
    })

    await hydrateRemote()
    await flushRemote()

    expect(localStorage.getItem("settings.v3")).toBe("pending")
    expect(localStorage.getItem(PENDING_KEY)).toBeNull()
    expect(requests.find((request) => request.method === "PUT")?.body).toEqual({
      items: [{ key: "settings.v3", value: "pending" }],
    })
  })

  test("switching user clears the previous owner's synced cache and pending edits", async () => {
    localStorage.setItem(OWNER_KEY, "u1")
    localStorage.setItem(MIGRATED_KEY, "1")
    localStorage.setItem("settings.v3", "old-user")
    localStorage.setItem(PENDING_KEY, JSON.stringify({ "settings.v3": { op: "set", value: "old-pending" } }))
    mockFetch({
      scope: "u2",
      items: [{ key: "opencode.global.dat:language", value: '{"locale":"en"}' }],
    })

    await hydrateRemote()

    expect(localStorage.getItem(OWNER_KEY)).toBe("u2")
    expect(localStorage.getItem("settings.v3")).toBeNull()
    expect(localStorage.getItem(PENDING_KEY)).toBeNull()
    expect(localStorage.getItem("opencode.global.dat:language")).toBe('{"locale":"en"}')
  })

  test("write-through flushes sets and deletes, coalescing per key", async () => {
    const { requests } = mockFetch({ scope: "u1", items: [] })
    await hydrateRemote()

    remoteSet("settings.v3", '"one"')
    remoteSet("settings.v3", '"two"')
    remoteSet("opencode.global.dat:layout", '{"a":1}')
    await flushRemote()

    expect(requests.find((request) => request.method === "PUT")?.body).toEqual({
      items: [
        { key: "settings.v3", value: '"two"' },
        { key: "opencode.global.dat:layout", value: '{"a":1}' },
      ],
    })
    expect(localStorage.getItem(PENDING_KEY)).toBeNull()

    remoteDelete("settings.v3")
    await flushRemote()
    expect(requests.find((request) => request.method === "POST")?.body).toEqual({ keys: ["settings.v3"] })
    expect(localStorage.getItem(PENDING_KEY)).toBeNull()
  })

  test("a 401 leaves local state untouched and allows a later retry", async () => {
    localStorage.setItem("settings.v3", '"local"')
    mockFetch({ status: 401 })
    await hydrateRemote()
    expect(localStorage.getItem("settings.v3")).toBe('"local"')
    expect(localStorage.getItem(MIGRATED_KEY)).toBeNull()

    localStorage.setItem(MIGRATED_KEY, "1")
    localStorage.setItem(OWNER_KEY, "u1")
    mockFetch({ scope: "u1", items: [{ key: "settings.v3", value: '"remote"' }] })
    await hydrateRemote()
    expect(localStorage.getItem("settings.v3")).toBe('"remote"')
  })
})
