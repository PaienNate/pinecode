import { afterEach, describe, expect, test } from "vitest"
import { readBuildVersion } from "./version"

function injectMeta(content?: string) {
  document.head.innerHTML = content === undefined ? "" : `<meta name="pinecode-version" content="${content}">`
}

afterEach(() => {
  document.head.innerHTML = ""
})

describe("readBuildVersion", () => {
  test("reads the version the server injected", () => {
    injectMeta("rev abc1234")

    expect(readBuildVersion()).toBe("rev abc1234")
  })

  test("is undefined when no server injected one", () => {
    injectMeta()

    expect(readBuildVersion()).toBeUndefined()
  })

  test("ignores empty content", () => {
    injectMeta("")

    expect(readBuildVersion()).toBeUndefined()
  })
})
