import assert from "node:assert/strict"
import { test } from "vitest"
import type * as module from "./collection"

const source = "./collection.ts"
const { transitionCollection }: typeof module = await import(source)

test("an unsuccessful team load is not an empty collection and is retryable", () => {
  const first = new AbortController()
  const second = new AbortController()
  const loading = transitionCollection<string>({ type: "idle" }, { type: "load", request: first })
  const failed = transitionCollection(loading, { type: "failed", request: first })
  assert.deepEqual(failed, { type: "failed" })
  const retry = transitionCollection(failed, { type: "load", request: second })
  assert.equal(transitionCollection(retry, { type: "ready", request: first, values: ["stale"] }), retry)
  assert.deepEqual(transitionCollection(retry, { type: "ready", request: second, values: [] }), { type: "ready", values: [] })
})
