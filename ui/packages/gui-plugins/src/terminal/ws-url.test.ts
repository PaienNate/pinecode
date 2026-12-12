import { describe, expect, test } from "vitest"
import { terminalWSURL } from "./ws-url"

describe("terminalWSURL", () => {
  test("converts http and https origins to ws and wss terminal endpoints", () => {
    expect(terminalWSURL("http://127.0.0.1:4007", "term_abc123")).toBe(
      "ws://127.0.0.1:4007/api/terminal/ws/term_abc123",
    )
    expect(terminalWSURL("https://code.example.com/app/", "term/1")).toBe(
      "wss://code.example.com/api/terminal/ws/term%2F1",
    )
  })
})
