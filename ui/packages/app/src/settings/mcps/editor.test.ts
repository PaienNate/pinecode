import { describe, expect, test } from "bun:test"
import { disabledToolsOf, withToolEnabled } from "./editor"

// The tool switches sit beside the entry's text and edit that text, so these two helpers are what
// keeps the switch and the JSON from disagreeing.

describe("reading the tools an entry keeps off", () => {
  test("reads the names an entry lists", () => {
    expect(disabledToolsOf(`{"command":"npx","disabledTools":["write","delete"]}`)).toEqual(["write", "delete"])
  })

  test("answers nothing for an entry that names none, or for text that is not an entry", () => {
    expect(disabledToolsOf(`{"command":"npx"}`)).toEqual([])
    expect(disabledToolsOf(`{ not json`)).toEqual([])
    expect(disabledToolsOf(`["write"]`)).toEqual([])
    // A list holding something that is not a name cannot be switched, so it is not shown as if it could.
    expect(disabledToolsOf(`{"command":"npx","disabledTools":["write",7]}`)).toEqual(["write"])
  })
})

describe("switching a tool", () => {
  const entry = `{\n  "command": "npx",\n  "args": ["-y"]\n}`

  test("off adds the name and on takes it away", () => {
    const off = withToolEnabled(entry, "write", false)
    expect(disabledToolsOf(off)).toEqual(["write"])

    const back = withToolEnabled(off, "write", true)
    expect(disabledToolsOf(back)).toEqual([])
  })

  test("an emptied list loses the key instead of leaving an empty array", () => {
    const off = withToolEnabled(entry, "write", false)
    const back = withToolEnabled(off, "write", true)

    expect(back).not.toContain("disabledTools")
  })

  test("the rest of the entry is carried across untouched", () => {
    const off = withToolEnabled(entry, "write", false)
    const parsed = JSON.parse(off)

    expect(parsed.command).toBe("npx")
    expect(parsed.args).toEqual(["-y"])
  })

  test("text that cannot be edited is handed back as it was", () => {
    expect(withToolEnabled("{ not json", "write", false)).toBe("{ not json")
    expect(withToolEnabled("[1,2]", "write", false)).toBe("[1,2]")
  })
})
