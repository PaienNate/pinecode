import { expect, test } from "bun:test"
import { initialBalanceState, transition } from "./machine"
import type { ProviderBalance } from "@opencode/client/heyapi"
const row: ProviderBalance = { providerID: "one", name: "GLM", adapter: "glm-coding", state: "unqueried", entries: [], warnings: [] }
test("new target rejects old responses and clears previous accounts", () => {
 let s = transition(initialBalanceState(), { type: "load", target: "a" })
 const attempt = s.attempt
 s = transition(s, { type: "load", target: "b" })
 expect(transition(s, { type: "listed", attempt, rows: [row] })).toBe(s)
 expect(s.rows).toEqual([])
})
test("refresh claims synchronously and single failures preserve other rows", () => {
 let s = transition(initialBalanceState(), { type: "load", target: "a" })
 s = transition(s, { type: "listed", attempt: s.attempt, rows: [row, { ...row, providerID: "two" }] })
 s = transition(s, { type: "refresh", ids: ["one"] })
 expect(transition(s, { type: "refresh", ids: ["one"] })).toBe(s)
 s = transition(s, { type: "failed", attempt: s.attempt, id: "one" })
 expect(s.rows[1].state).toBe("unqueried")
 expect(s.pending).toEqual([])
 expect(s.phase).toBe("ready")
})
test("dispose ignores all late results", () => {
 let s = transition(initialBalanceState(), { type: "load", target: "a" })
 const attempt = s.attempt
 s = transition(s, { type: "dispose" })
 expect(transition(s, { type: "listed", attempt, rows: [row] })).toBe(s)
})
