import assert from "node:assert/strict"
import { test } from "vitest"
import type * as module from "./visibility-targets"

const source = "./visibility-targets.ts"
const { visibilityTargets }: typeof module = await import(source)

test("bulk targets are the full provider or free group, not search matches", () => {
  const all = [
    { id: "match", provider: { id: "a" }, free: false },
    { id: "unmatched", provider: { id: "a" }, free: false },
    { id: "free-a", provider: { id: "a" }, free: true },
    { id: "free-b", provider: { id: "b" }, free: true },
    { id: "other", provider: { id: "b" }, free: false },
  ]
  const free = (item: (typeof all)[number]) => item.free
  assert.deepEqual(visibilityTargets(all, "a", false, free).map((item) => item.id), ["match", "unmatched"])
  assert.deepEqual(visibilityTargets(all, "a", true, free).map((item) => item.id), ["free-a", "free-b"])
})
