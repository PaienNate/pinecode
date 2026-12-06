import { expect, test } from "vitest"
import { OpenCode } from "../src/promise/index"

test("session.create forwards parentID from the Promise client", async () => {
  let body: unknown
  const client = OpenCode.make({
    baseUrl: "http://localhost:3000",
    fetch: async (input, init) => {
      body = await new Request(input, init).json()
      return Response.json({ data: { id: "ses_child" } })
    },
  })

  const child = await client.session.create({ parentID: "ses_parent", title: "Child" })

  expect(child.id).toBe("ses_child")
  expect(body).toEqual({ parentID: "ses_parent", title: "Child" })
})
