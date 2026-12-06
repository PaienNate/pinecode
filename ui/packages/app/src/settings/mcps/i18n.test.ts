import { describe, expect, test } from "vitest"
import { dict as en } from "../../runtime/i18n/en"
import zh from "../../runtime/i18n/zh"

// The dialog renders a server's name through the i18n template, whose
// placeholders are written {{name}} — two braces. A key written with one brace is
// not substituted at all, which is how the delete confirmation once rendered the
// literal text "删除 {name}？" instead of naming the server.
const keys = [
  "settings.mcp.action.edit",
  "settings.mcp.action.remove",
  "settings.mcp.remove.title",
  "settings.mcp.remove.failed",
] as const

describe("MCP editor copy", () => {
  for (const [locale, tree] of [
    ["en", en as Record<string, string>],
    ["zh", zh as Record<string, string>],
  ] as const) {
    test(`${locale} names the server through the double-brace placeholder`, () => {
      for (const key of keys) {
        const value = tree[key]
        expect(value).toEqual(expect.any(String))
        expect(value).toContain("{{name}}")
        // Removing every good placeholder must leave no bare one behind.
        expect(value.split("{{name}}").join("")).not.toContain("{name}")
      }
    })
  }
})
