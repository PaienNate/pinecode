import { strict as assert } from "node:assert"
import { test } from "node:test"
import { parseBoard } from "./board.ts"

test("JSON Canvas preserves supported cards and drops dangling edges", () => {
  const node = (id: string, type: string) => ({ id, type, x: 0, y: 0, width: 200, height: 100 })
  const board = parseBoard(JSON.stringify({ nodes: [node("a", "text"), node("b", "group"), node("c", "link"), node("d", "file"), node("e", "invalid")], edges: [{ id: "good", fromNode: "a", toNode: "b" }, { id: "bad", fromNode: "a", toNode: "e" }] }))
  assert.deepEqual(board.nodes.map(n => n.id), ["a", "b", "c", "d"])
  assert.deepEqual(board.edges.map(e => e.id), ["good"])
  assert.throws(() => parseBoard("null"))
})
