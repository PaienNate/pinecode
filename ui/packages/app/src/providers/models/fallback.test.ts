import { describe, expect, test } from "vitest"
import { defaultCatalogModel, latestSessionModel, type ProviderFallbackSource } from "./fallback"

describe("model fallback helpers", () => {
  test("latestSessionModel picks the newest valid root session model and ignores subagents", () => {
    const valid = (m: { providerID: string; modelID: string }) => m.modelID !== "prv_old/removed"

    const picked = latestSessionModel(
      [
        {
          model: { providerID: "prv_ds", id: "prv_ds/deepseek-flash" },
          time: { updated: 100 },
        },
        {
          model: { providerID: "prv_acp", id: "prv_acp/gemini-4-neon" },
          time: { updated: 300 },
        },
        {
          parentID: "ses_parent",
          model: { providerID: "prv_ds", id: "prv_ds/deepseek-flash" },
          time: { updated: 500 },
        },
        {
          model: { providerID: "prv_old", id: "prv_old/removed" },
          time: { updated: 900 },
        },
      ],
      valid,
    )

    expect(picked).toEqual({ providerID: "prv_acp", modelID: "prv_acp/gemini-4-neon" })
  })

  test("defaultCatalogModel prefers a provider with an explicit defaultModel over an earlier provider without one", () => {
    const providers: ProviderFallbackSource[] = [
      {
        id: "prv_ds",
        models: { "prv_ds/deepseek-flash": { id: "prv_ds/deepseek-flash" } },
      },
      {
        id: "prv_acp",
        defaultModel: "gemini-4-neon",
        models: {
          "prv_acp/gemini-3": { id: "prv_acp/gemini-3" },
          "prv_acp/gemini-4-neon": { id: "prv_acp/gemini-4-neon" },
        },
      },
    ]

    const picked = defaultCatalogModel(
      providers,
      {
        prv_ds: "prv_ds/deepseek-flash",
        prv_acp: "prv_acp/gemini-4-neon",
      },
      () => true,
    )

    expect(picked).toEqual({ providerID: "prv_acp", modelID: "prv_acp/gemini-4-neon" })
  })

  test("defaultCatalogModel falls back to the first connected provider model when no defaultModel is configured", () => {
    const providers: ProviderFallbackSource[] = [
      {
        id: "prv_ds",
        models: { "prv_ds/deepseek-flash": { id: "prv_ds/deepseek-flash" } },
      },
    ]

    const picked = defaultCatalogModel(providers, {}, () => true)
    expect(picked).toEqual({ providerID: "prv_ds", modelID: "prv_ds/deepseek-flash" })
  })
})
