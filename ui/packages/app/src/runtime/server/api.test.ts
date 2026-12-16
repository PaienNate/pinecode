import { describe, expect, test } from "vitest"
import { personalFileDownloadUrl } from "./api"

describe("personalFileDownloadUrl", () => {
  test("builds direct download URL when no Basic Auth password is set", () => {
    expect(personalFileDownloadUrl({ url: "http://127.0.0.1:4007" }, "/home/user/测试 文档.pdf")).toBe(
      "http://127.0.0.1:4007/api/personal/files/download?path=%2Fhome%2Fuser%2F%E6%B5%8B%E8%AF%95+%E6%96%87%E6%A1%A3.pdf",
    )
  })

  test("preserves subpath on reverse-proxied server URLs", () => {
    expect(personalFileDownloadUrl({ url: "https://example.com/pinecode" }, "/tmp/a.zip")).toBe(
      "https://example.com/pinecode/api/personal/files/download?path=%2Ftmp%2Fa.zip",
    )
  })

  test("returns undefined when Basic Auth password is required", () => {
    expect(personalFileDownloadUrl({ url: "http://127.0.0.1:4007", password: "secret" }, "/tmp/a.zip")).toBeUndefined()
  })
})
