import { strict as assert } from "node:assert"
import { test } from "node:test"
import { reduceUpload, type UploadState } from "./upload-machine.ts"

test("upload batch snapshots destination and ignores results after cancel", () => {
  const initial: UploadState = { status: "idle" }
  const first = reduceUpload(initial, { type: "start", id: 1, folder: "docs", names: ["a", "b"] })
  assert.equal(first.status, "running")
  if (first.status !== "running") return
  assert.equal(first.folder, "docs")
  const progress = reduceUpload(first, { type: "progress", id: 1, index: 1, loaded: 3 })
  const failed = reduceUpload(progress, { type: "result", id: 1, index: 0, error: "409" })
  assert.equal(failed.status, "running")
  if (failed.status !== "running") return
  assert.deepEqual(failed.entries, [{ name: "a", status: "error", error: "409" }, { name: "b", status: "pending", loaded: 3 }])
  const cancelled = reduceUpload(failed, { type: "cancel", id: 1 })
  assert.equal(cancelled.status, "cancelled")
  assert.equal(reduceUpload(cancelled, { type: "result", id: 1, index: 1 }), cancelled)
  const next = reduceUpload(cancelled, { type: "start", id: 2, folder: "other", names: ["c"] })
  assert.equal(reduceUpload(next, { type: "progress", id: 1, index: 0, loaded: 99 }), next)
})
