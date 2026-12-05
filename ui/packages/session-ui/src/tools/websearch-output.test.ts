import assert from "node:assert/strict"
import { test } from "node:test"
import { parseWebSearchOutput } from "./websearch-output.ts"

test("PineCode search output exposes diagnostics and only safe links", () => {
  assert.deepEqual(parseWebSearchOutput(JSON.stringify({
    engines: [{ engine: "searxng", status: "ok", results: 1 }],
    results: [
      { url: "https://go.dev/" }, { url: "https://go.dev/" },
      { url: "javascript:alert(1)" }, { url: "https://user:password@example.com" },
    ],
  })), { urls: ["https://go.dev/"], reports: [{ engine: "searxng", status: "ok", results: 1 }] })
  assert.equal(parseWebSearchOutput("URL: https://go.dev/"), undefined)
})
