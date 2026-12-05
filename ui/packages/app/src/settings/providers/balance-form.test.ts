import { expect, test } from "bun:test"
import { balancePayload, balanceDraft } from "./balance-form"

test("model refresh never submits unfinished balance draft", () => {
 const d = balanceDraft({ adapter: "newapi", endpoint: "https://old.example", unit: "quota" })
 d.endpoint = "unfinished"
 expect(balancePayload(d, false)).toEqual({})
})
test("credential omission, replacement and explicit clear are distinct", () => {
 const d = balanceDraft({ adapter: "glm-coding" })
 expect(balancePayload(d, true).balanceToken).toBeUndefined()
 d.token = "new-secret"
 expect(balancePayload(d, true).balanceToken).toBe("new-secret")
 d.clear = true
 expect(balancePayload(d, true).balanceToken).toBe("")
})
test("raw quota has no implicit currency conversion", () => {
 const d = balanceDraft({ adapter: "newapi", endpoint: "https://site.example" })
 expect(balancePayload(d, true).balance).toMatchObject({ unit: "quota", quotaPerUnit: 1 })
})
