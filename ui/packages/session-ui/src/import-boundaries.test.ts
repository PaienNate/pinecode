import { glob } from "node:fs/promises"
import { join } from "node:path"
import { readFile } from "node:fs/promises"
import { describe, expect, test } from "vitest"
import { Effect } from "effect"

const forbidden = /["']@opencode\/(?:core|sdk|server)(?:\/[^"']*)?["']/

const oldSession = /(?:SessionV1|session-v1|legacy-message|legacy-message-values)/

describe("Session UI package boundaries", () => {
  test("does not import server runtime packages", async () => {
    expect(await findViolations(forbidden)).toEqual([])
  })

  test("does not declare server runtime dependencies", async () => {
    const pkg = await readFile(new URL("../package.json", import.meta.url), "utf8").then((text) => JSON.parse(text))
    const dependencies = pkg.dependencies as Record<string, string>

    expect(dependencies["@opencode/core"]).toBeUndefined()
    expect(dependencies["@opencode/sdk"]).toBeUndefined()
    expect(dependencies["@opencode/server"]).toBeUndefined()
  })

  test("does not contain old Session message boundaries", async () => {
    expect(await findViolations(oldSession)).toEqual([])
  })

  test("exports the current Session document surface", async () => {
    const pkg = await readFile(new URL("../package.json", import.meta.url), "utf8").then((text) => JSON.parse(text))
    const exports = pkg.exports as Record<string, string>

    expect(exports["./actions"]).toBe("./src/actions.ts")
    expect(exports["./document"]).toBe("./src/document.ts")
    expect(exports["./message"]).toBe("./src/message/current-message.tsx")
    expect(exports["./message-part"]).toBe("./src/components/message-part.tsx")
    expect(exports["./timeline"]).toBe("./src/timeline/session-timeline.tsx")
    expect(exports["./timeline/projection"]).toBe("./src/timeline/projection.ts")
  })
})

async function findViolations(pattern: RegExp) {
  const files = await Array.fromAsync(glob("**/*.{ts,tsx}", { cwd: import.meta.dirname })).then((files) => files.map((file) => join(import.meta.dirname, file)))

  const matches = await Effect.runPromise(
    Effect.forEach(
      files.filter((path) => path !== import.meta.filename),
      (path) =>
        Effect.promise(async () =>
          pattern.test(await readFile(path, "utf8")) ? path.slice(import.meta.dirname.length + 1) : undefined,
        ),
      { concurrency: 8 },
    ),
  )

  return matches.filter((path) => path !== undefined)
}
