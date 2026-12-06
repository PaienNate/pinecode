import { createRoot } from "solid-js"
import { describe, expect, test, vi } from "vitest"
import { createBalanceController } from "./controller"

type SDK = { url: string; http: { url: string } }

// A fake server: list returns the rows it is told to, refresh returns the row
// for the id it names. Every request is counted so a runaway loop is visible.
function fakeServer(rows: () => unknown[], onRefresh?: (id: string) => unknown) {
  const calls: { url: string; method: string }[] = []
  const fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = input instanceof Request ? input.url : input.toString()
    const method = input instanceof Request ? input.method : (init?.method ?? "GET")
    calls.push({ url, method })
    const body = url.includes("/balance/refresh")
      ? { data: onRefresh?.(decodeURIComponent(url.split("/").slice(-3)[0])) ?? rows()[0] }
      : { data: rows() }
    return new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } })
  })
  return { fetch: fetch as unknown as typeof globalThis.fetch, calls }
}

const sdk = { url: "http://localhost:4007", http: { url: "http://localhost:4007" } } as unknown as SDK

const row = (providerID: string, state: string, nextRefreshAt?: string) => ({
  providerID,
  name: providerID,
  adapter: "glm-coding",
  state,
  entries: [],
  warnings: [],
  ...(nextRefreshAt ? { nextRefreshAt } : {}),
})

// Drain microtasks and let any timer-based follow-up settle.
const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve()
  await new Promise((resolve) => setTimeout(resolve, 30))
}

const lists = (calls: { url: string }[]) => calls.filter((call) => call.url.endsWith("/api/provider/balances")).length
const refreshes = (calls: { url: string }[]) => calls.filter((call) => call.url.includes("/balance/refresh")).length

describe("balance controller", () => {
  test("mounting lists once and does not re-run the effect on its own state", async () => {
    const server = fakeServer(() => [])
    const controller = createRoot((dispose) => ({ dispose, ...createBalanceController(() => sdk as never, server.fetch) }))

    await settle()

    expect(lists(server.calls)).toBe(1)
    expect(refreshes(server.calls)).toBe(0)
    expect(controller.state().phase).toBe("ready")

    controller.dispose()
  })

  test("an unqueried provider is refreshed once, not in a loop", async () => {
    // The refresh response stays unqueried (the provider still has no reading),
    // the case that re-triggers a naive list -> refresh loop.
    const server = fakeServer(() => [row("one", "unqueried")], () => row("one", "unqueried"))
    const controller = createRoot((dispose) => ({ dispose, ...createBalanceController(() => sdk as never, server.fetch) }))

    await settle()

    expect(lists(server.calls)).toBe(1)
    expect(refreshes(server.calls)).toBe(1)
    expect(controller.state().pending).toEqual([])

    controller.dispose()
  })

  test("a due provider refreshes once", async () => {
    const due = row("one", "ready", new Date(Date.now() - 1000).toISOString())
    const server = fakeServer(() => [due], () => due)
    const controller = createRoot((dispose) => ({ dispose, ...createBalanceController(() => sdk as never, server.fetch) }))

    await settle()

    expect(lists(server.calls)).toBe(1)
    expect(refreshes(server.calls)).toBe(1)

    controller.dispose()
  })

  test("a not-yet-due provider is left alone on mount", async () => {
    const fresh = row("one", "ready", new Date(Date.now() + 60_000).toISOString())
    const server = fakeServer(() => [fresh], () => fresh)
    const controller = createRoot((dispose) => ({ dispose, ...createBalanceController(() => sdk as never, server.fetch) }))

    await settle()

    expect(lists(server.calls)).toBe(1)
    expect(refreshes(server.calls)).toBe(0)

    controller.dispose()
  })
})
