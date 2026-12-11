import { describe, expect, test } from "vitest"
import {
  NEURALDEEP_API_BASE_OPTIONS,
  OPENCODE_API_BASE_OPTIONS,
  PROVIDER_PRESETS,
  acpDraftFromConfig,
  acpPayloadFromDraft,
  matchCanonicalBaseURL,
  nextAvailableSlug,
  providerAPIKeyEnvVar,
  providerCapabilities,
} from "./presets"

describe("providerCapabilities", () => {
  test("codex is keyless OAuth only without baseURL", () => {
    const c = providerCapabilities("codex")
    expect(c.hasOAuthSignIn).toBe(true)
    expect(c.authProviderType).toBe("codex")
    expect(c.hasAPIKey).toBe(false)
    expect(c.hasBaseURLText).toBe(false)
    expect(c.baseURLOptions).toBeUndefined()
    expect(c.hasACP).toBe(false)
  })

  test("acp has ACP config only, no baseURL, no API key, no HTTP timeout", () => {
    const c = providerCapabilities("acp")
    expect(c.hasACP).toBe(true)
    expect(c.hasAPIKey).toBe(false)
    expect(c.hasBaseURLText).toBe(false)
    expect(c.hasOAuthSignIn).toBe(false)
    expect(c.hasHTTPTimeout).toBe(false)
  })

  test("kimi switches between subscription OAuth and platform API key", () => {
    const sub = providerCapabilities("kimi", "subscription")
    expect(sub.hasKimiVariant).toBe(true)
    expect(sub.hasOAuthSignIn).toBe(true)
    expect(sub.authProviderType).toBe("kimi")
    expect(sub.hasAPIKey).toBe(false)
    expect(sub.hasBaseURLText).toBe(false)

    const plat = providerCapabilities("kimi", "platform")
    expect(plat.hasKimiVariant).toBe(true)
    expect(plat.hasOAuthSignIn).toBe(false)
    expect(plat.authProviderType).toBeUndefined()
    expect(plat.hasAPIKey).toBe(true)
    expect(plat.hasBaseURLText).toBe(false)
  })

  test("neuraldeep and opencode offer official endpoint choices plus OAuth and optional key", () => {
    const nd = providerCapabilities("neuraldeep")
    expect(nd.baseURLOptions).toEqual(NEURALDEEP_API_BASE_OPTIONS)
    expect(nd.hasOAuthSignIn).toBe(true)
    expect(nd.hasAPIKey).toBe(true)
    expect(nd.supportsKeyShadowing).toBe(true)

    const oc = providerCapabilities("opencode")
    expect(oc.baseURLOptions).toEqual(OPENCODE_API_BASE_OPTIONS)
    expect(oc.hasOAuthSignIn).toBe(true)
    expect(oc.hasAPIKey).toBe(true)
    expect(oc.supportsKeyShadowing).toBe(true)
  })

  test("devin hides baseURL and supports browser OAuth plus optional session token", () => {
    const c = providerCapabilities("devin")
    expect(c.hasBaseURLText).toBe(false)
    expect(c.baseURLOptions).toBeUndefined()
    expect(c.hasOAuthSignIn).toBe(true)
    expect(c.hasAPIKey).toBe(true)
    expect(c.supportsKeyShadowing).toBe(true)
  })

  test("openai and anthropic expose userAgent; openai also exposes wireAPI and balance", () => {
    const oai = providerCapabilities("openai")
    expect(oai.hasBaseURLText).toBe(true)
    expect(oai.hasUserAgent).toBe(true)
    expect(oai.hasWireAPI).toBe(true)
    expect(oai.hasBalance).toBe(true)

    const anth = providerCapabilities("anthropic")
    expect(anth.hasBaseURLText).toBe(true)
    expect(anth.hasUserAgent).toBe(true)
    expect(anth.hasWireAPI).toBe(false)
    expect(anth.hasBalance).toBe(false)
  })

  test("clientPreset picker is offered on the two rows that reach the original endpoint", () => {
    expect(providerCapabilities("openai").hasClientPreset).toBe(true)
    expect(providerCapabilities("deepseek").hasClientPreset).toBe(true)
    // anthropic has its own user_agent switch and no preset; the rest never read it.
    expect(providerCapabilities("anthropic").hasClientPreset).toBe(false)
    expect(providerCapabilities("codex").hasClientPreset).toBe(false)
    expect(providerCapabilities("neuraldeep").hasClientPreset).toBe(false)
  })
})

describe("provider preset & serialization helpers", () => {
  test("covers all active backend provider presets plus compatible preset", () => {
    const types = new Set(PROVIDER_PRESETS.map((p) => p.providerType))
    expect([...types].sort()).toEqual([
      "acp",
      "anthropic",
      "codex",
      "deepseek",
      "devin",
      "kimi",
      "neuraldeep",
      "openai",
    ])
    expect(PROVIDER_PRESETS.some((p) => p.id === "compatible")).toBe(true)
  })

  test("matches canonical base URL ignoring trailing slash and case", () => {
    expect(matchCanonicalBaseURL("https://API.NEURALDEEP.TECH/v1/", NEURALDEEP_API_BASE_OPTIONS)).toBe(
      "https://api.neuraldeep.tech/v1",
    )
    expect(matchCanonicalBaseURL("https://evil.example/v1", NEURALDEEP_API_BASE_OPTIONS)).toBe("")
  })

  test("derives conventional env var name", () => {
    expect(providerAPIKeyEnvVar("my-openai")).toBe("MY_OPENAI_API_KEY")
    expect(providerAPIKeyEnvVar("123bad")).toBe("")
  })

  test("picks unique auto-generated slugs for duplicate provider types", () => {
    expect(nextAvailableSlug("codex", [])).toBe("codex")
    expect(nextAvailableSlug("codex", ["codex"])).toBe("codex-2")
    expect(nextAvailableSlug("codex", ["codex", "codex-2"])).toBe("codex-3")
    expect(nextAvailableSlug("OpenAI", ["openai"])).toBe("openai-2")
  })

  test("round-trips ACP draft to payload", () => {
    const draft = acpDraftFromConfig({
      command: "claude-agent-acp",
      args: ["--stdio"],
      cwd: "${CWD}",
      authMethod: "api-key",
      permissions: "allow",
      process: "per_session",
      idleTimeoutMS: 60000,
      env: { FOO: "bar=baz" },
      modes: { agent: "code", plan: "plan", ask: "ask" },
    })
    expect(acpPayloadFromDraft(draft)).toEqual({
      command: "claude-agent-acp",
      args: ["--stdio"],
      cwd: "${CWD}",
      authMethod: "api-key",
      permissions: "allow",
      process: "per_session",
      idleTimeoutMS: 60000,
      env: { FOO: "bar=baz" },
      modes: { agent: "code", plan: "plan", ask: "ask" },
    })
  })
})
