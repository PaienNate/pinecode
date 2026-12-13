import { describe, expect, test } from "vitest"
import { summarizeSidebarActivity } from "./project-avatar-state"

describe("summarizeSidebarActivity", () => {
  test("returns idle when all counts are zero", () => {
    expect(summarizeSidebarActivity({ running: 0, failed: 0, waiting: 0, done: 0 })).toEqual({
      state: "idle",
      running: 0,
      failed: 0,
      waiting: 0,
      done: 0,
    })
  })

  test("prioritizes error > waiting > running > done", () => {
    expect(summarizeSidebarActivity({ running: 2, failed: 1, waiting: 1, done: 3 }).state).toBe("error")
    expect(summarizeSidebarActivity({ running: 2, failed: 0, waiting: 1, done: 3 }).state).toBe("waiting")
    expect(summarizeSidebarActivity({ running: 2, failed: 0, waiting: 0, done: 3 }).state).toBe("running")
    expect(summarizeSidebarActivity({ running: 0, failed: 0, waiting: 0, done: 3 }).state).toBe("done")
  })
})
