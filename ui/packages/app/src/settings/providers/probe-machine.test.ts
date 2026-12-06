import assert from "node:assert/strict"
import { test } from "vitest"
import type { ProbeState } from "./probe-machine"
import type * as module from "./probe-machine"

// Node runs this pure test directly; the app's TypeScript project uses bundler resolution.
const source = "./probe-machine.ts"
const { transitionProbe }: typeof module = await import(source)

test("only the active draft probe can publish candidates", () => {
  const old = new AbortController()
  const current = new AbortController()
  let state: ProbeState = { type: "idle" }
  state = transitionProbe(state, { type: "start", request: old })
  assert.equal(transitionProbe(state, { type: "start", request: current }), state)
  state = transitionProbe(state, { type: "reset" })
  state = transitionProbe(state, { type: "start", request: current })
  assert.equal(transitionProbe(state, { type: "success", request: old, models: [{ id: "old" }] }), state)
  state = transitionProbe(state, { type: "failure", request: current })
  assert.equal(state.type, "failed")
  state = transitionProbe(state, { type: "start", request: current })
  state = transitionProbe(state, { type: "success", request: current, models: [{ id: "fresh" }] })
  assert.deepEqual(state, { type: "ready", models: [{ id: "fresh" }] })
  state = transitionProbe(state, { type: "dispose" })
  assert.equal(transitionProbe(state, { type: "start", request: old }), state)
})
