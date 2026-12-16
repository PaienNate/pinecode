import { describe, expect, test } from "vitest"
import { createRoot, createSignal } from "solid-js"
import { createTitleModelSelection, extractGlobalDefaultModel, parseTitleModelRef } from "./title-model"

describe("title model selection", () => {
  test("parses provider/model and optional effort variant", () => {
    expect(parseTitleModelRef("")).toBeUndefined()
    expect(parseTitleModelRef("anthropic/claude-haiku-5-5")).toEqual({
      providerID: "anthropic",
      modelID: "claude-haiku-5-5",
    })
    expect(parseTitleModelRef("openrouter/openai/gpt-5-mini#low")).toEqual({
      providerID: "openrouter",
      modelID: "openai/gpt-5-mini",
      variant: "low",
    })
    expect(parseTitleModelRef("anthropic/claude-haiku-5-5#")).toEqual({
      providerID: "anthropic",
      modelID: "claude-haiku-5-5",
    })
    expect(parseTitleModelRef("not-a-model")).toBeUndefined()
  })

  test("coalesces model and variant selection from DialogSelectModel into a single config write", async () => {
    const writes: string[] = []

    await createRoot(async (dispose) => {
      try {
        const [current, setCurrent] = createSignal("")

        const selection = createTitleModelSelection(
          {
            ready: Object.assign(() => true, { promise: undefined }),
            listed: () => [],
            find: () => undefined,
            favorite: { list: () => [], toggle() {} },
            setVisibility() {},
          },
          {
            current,
            select: (value) => {
              writes.push(value)
              setCurrent(value)
            },
          },
        )

        selection.set({ providerID: "anthropic", modelID: "claude-haiku-5-5" })
        selection.variant.set("low")
        await Promise.resolve()

        expect(writes).toEqual(["anthropic/claude-haiku-5-5#low"])
        expect(selection.variant.current({ providerID: "anthropic", modelID: "claude-haiku-5-5" })).toBe("low")
        expect(selection.variant.current({ providerID: "openai", modelID: "gpt-5-mini" })).toBeUndefined()

        selection.set({ providerID: "openai", modelID: "gpt-5-mini" })
        await Promise.resolve()

        expect(writes).toEqual(["anthropic/claude-haiku-5-5#low", "openai/gpt-5-mini"])
      } finally {
        dispose()
      }
    })
  })

  test("extractGlobalDefaultModel formats object and string model entries and returns empty when unset", () => {
    expect(extractGlobalDefaultModel([{ type: "document", info: {} }])).toBe("")
    expect(
      extractGlobalDefaultModel([
        {
          type: "document",
          info: { model: { providerID: "prv_acp", id: "gemini-4-neon", variant: "high" } },
        },
      ]),
    ).toBe("prv_acp/gemini-4-neon#high")
    expect(
      extractGlobalDefaultModel([
        {
          type: "document",
          info: { model: "prv_ds/deepseek-flash" },
        },
      ]),
    ).toBe("prv_ds/deepseek-flash")
  })
})
