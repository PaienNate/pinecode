import { expect, test } from "bun:test"
import { transition, type Editor } from "./machine"
const a = { key: "agent", source: "default", default: "default", custom: false }
const b = { ...a, key: "staff" }
const state: Editor = { status: "editing", items: [a, b], selected: a, draft: a.source }
test("save failure preserves the draft and rejects a late result", () => {
  const editing = transition(state, { type: "edit", draft: "new" })
  const saving = transition(editing, { type: "save" })
  expect(transition(saving, { type: "select", key: "staff" })).toBe(saving)
  expect(transition(saving, { type: "saved", item: b })).toBe(saving)
  const failed = transition(saving, { type: "failed", error: "invalid" })
  expect(failed).toMatchObject({ status: "editing", draft: "new", error: "invalid", selected: a })
  expect(transition(failed, { type: "saved", item: a })).toBe(failed)
})
test("restoring selects the server default, not the stale draft", () => {
  const saving = transition({ ...state, draft: "custom" }, { type: "save" })
  expect(transition(saving, { type: "saved", item: a })).toMatchObject({
    status: "editing",
    draft: "default",
    selected: a,
  })
})
