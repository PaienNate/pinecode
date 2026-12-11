import type { ProviderAcpConfig } from "@opencode/client/heyapi"

export type ProviderType =
  | "openai"
  | "deepseek"
  | "anthropic"
  | "neuraldeep"
  | "opencode"
  | "codex"
  | "devin"
  | "kimi"
  | "acp"

export type ProviderPresetId = ProviderType | "compatible"

export type ProviderPreset = {
  id: ProviderPresetId
  label: string
  descriptionKey: string
  providerName: string
  providerType: ProviderType
  baseURL?: string
  baseURLPlaceholder?: string
  mode?: "subscription" | "platform"
  region?: "global" | "china"
  commandExample?: string
}

export const NEURALDEEP_API_BASE_OPTIONS = [
  {
    value: "https://api.neuraldeep.ru/v1",
    labelKey: "settings.providers.neuraldeep.baseRu",
  },
  {
    value: "https://api.neuraldeep.tech/v1",
    labelKey: "settings.providers.neuraldeep.baseTech",
  },
] as const

export const OPENCODE_API_BASE_OPTIONS = [
  {
    value: "https://opencode.ai/inference/go/v1",
    labelKey: "settings.providers.opencode.baseGo",
  },
  {
    value: "https://opencode.ai/inference/v1",
    labelKey: "settings.providers.opencode.baseConsole",
  },
] as const

export const PROVIDER_PRESETS: readonly ProviderPreset[] = [
  {
    id: "openai",
    label: "OpenAI",
    descriptionKey: "settings.providers.preset.openai.desc",
    providerName: "openai",
    providerType: "openai",
    baseURLPlaceholder: "https://api.openai.com/v1",
  },
  {
    id: "anthropic",
    label: "Anthropic",
    descriptionKey: "settings.providers.preset.anthropic.desc",
    providerName: "anthropic",
    providerType: "anthropic",
    baseURLPlaceholder: "https://api.anthropic.com",
  },
  {
    id: "deepseek",
    label: "DeepSeek",
    descriptionKey: "settings.providers.preset.deepseek.desc",
    providerName: "deepseek",
    providerType: "deepseek",
    baseURL: "https://api.deepseek.com/v1",
    baseURLPlaceholder: "https://api.deepseek.com/v1",
  },
  {
    id: "compatible",
    label: "OpenAI-compatible",
    descriptionKey: "settings.providers.preset.compatible.desc",
    providerName: "custom",
    providerType: "openai",
    baseURLPlaceholder: "http://127.0.0.1:11434/v1",
  },
  {
    id: "codex",
    label: "Codex",
    descriptionKey: "settings.providers.preset.codex.desc",
    providerName: "codex",
    providerType: "codex",
  },
  {
    id: "kimi",
    label: "Kimi",
    descriptionKey: "settings.providers.preset.kimi.desc",
    providerName: "kimi",
    providerType: "kimi",
    mode: "subscription",
    region: "global",
  },
  {
    id: "neuraldeep",
    label: "NeuralDeep",
    descriptionKey: "settings.providers.preset.neuraldeep.desc",
    providerName: "neuraldeep",
    providerType: "neuraldeep",
    baseURL: NEURALDEEP_API_BASE_OPTIONS[0].value,
  },
  {
    id: "devin",
    label: "Devin",
    descriptionKey: "settings.providers.preset.devin.desc",
    providerName: "devin",
    providerType: "devin",
  },
  {
    id: "acp",
    label: "ACP",
    descriptionKey: "settings.providers.preset.acp.desc",
    providerName: "acp",
    providerType: "acp",
    commandExample: "claude-agent-acp",
  },
] as const

export type ProviderCapabilities = {
  /** Free-text base URL input (openai, deepseek, anthropic). */
  hasBaseURLText: boolean
  /** Fixed official endpoint selector (neuraldeep, opencode). */
  baseURLOptions?: readonly { readonly value: string; readonly labelKey: string }[]
  /** Whether the provider accepts an API key / api_key_command / env var. */
  hasAPIKey: boolean
  /** Whether OAuth / device sign-in is the primary credential flow. */
  hasOAuthSignIn: boolean
  /** Sign-in provider type key passed to /api/provider/auth/{type}/{name}. */
  authProviderType?: "codex" | "neuraldeep" | "opencode" | "devin" | "kimi"
  /** Whether an explicit API key can coexist with and shadow a stored OAuth login. */
  supportsKeyShadowing: boolean
  /** Whether mode + region selectors are shown (kimi). */
  hasKimiVariant: boolean
  /** Whether the ACP stdio agent configuration section is shown (acp). */
  hasACP: boolean
  /** Whether user_agent selector is shown (openai, anthropic). */
  hasUserAgent: boolean
  /** Whether the simulated client fingerprint picker is shown (openai, deepseek). */
  hasClientPreset: boolean
  /** Whether wireAPI and custom HTTP headers are shown (openai). */
  hasWireAPI: boolean
  /** Whether balance fields are shown (openai, deepseek). */
  hasBalance: boolean
  /** Whether HTTP request timeout applies (everything except stdio acp). */
  hasHTTPTimeout: boolean
}

export function providerCapabilities(type: string, mode?: string): ProviderCapabilities {
  const normalizedType = type.trim()
  const kimiPlatform = normalizedType === "kimi" && mode === "platform"

  return {
    hasBaseURLText: normalizedType === "openai" || normalizedType === "deepseek" || normalizedType === "anthropic",
    baseURLOptions:
      normalizedType === "neuraldeep"
        ? NEURALDEEP_API_BASE_OPTIONS
        : normalizedType === "opencode"
          ? OPENCODE_API_BASE_OPTIONS
          : undefined,
    hasAPIKey:
      normalizedType !== "codex" &&
      normalizedType !== "acp" &&
      (normalizedType !== "kimi" || kimiPlatform),
    hasOAuthSignIn:
      normalizedType === "codex" ||
      normalizedType === "neuraldeep" ||
      normalizedType === "opencode" ||
      normalizedType === "devin" ||
      (normalizedType === "kimi" && !kimiPlatform),
    authProviderType:
      normalizedType === "codex" ||
      normalizedType === "neuraldeep" ||
      normalizedType === "opencode" ||
      normalizedType === "devin" ||
      (normalizedType === "kimi" && !kimiPlatform)
        ? normalizedType
        : undefined,
    supportsKeyShadowing:
      normalizedType === "neuraldeep" || normalizedType === "opencode" || normalizedType === "devin",
    hasKimiVariant: normalizedType === "kimi",
    hasACP: normalizedType === "acp",
    hasUserAgent: normalizedType === "openai" || normalizedType === "anthropic",
    hasClientPreset: normalizedType === "openai" || normalizedType === "deepseek",
    hasWireAPI: normalizedType === "openai",
    hasBalance: normalizedType === "openai" || normalizedType === "deepseek" || normalizedType === "acp",
    hasHTTPTimeout: normalizedType !== "acp",
  }
}

export function matchCanonicalBaseURL(
  value: string,
  options: readonly { readonly value: string; readonly labelKey: string }[],
): string {
  const trimmed = value.trim().replace(/\/+$/, "").toLowerCase()
  return options.find((opt) => opt.value.toLowerCase() === trimmed)?.value ?? ""
}

export function defaultBaseURLPlaceholder(type: string, presetId?: ProviderPresetId): string {
  if (presetId === "compatible") return "http://127.0.0.1:11434/v1"
  switch (type) {
    case "anthropic":
      return "https://api.anthropic.com"
    case "deepseek":
      return "https://api.deepseek.com/v1"
    default:
      return "https://api.openai.com/v1"
  }
}

const VALID_PROVIDER_NAME = /^[a-zA-Z][a-zA-Z0-9_-]*$/

export function providerAPIKeyEnvVar(name: string): string {
  const trimmed = name.trim()
  if (!VALID_PROVIDER_NAME.test(trimmed)) return ""
  return `${trimmed.replace(/-/g, "_").toUpperCase()}_API_KEY`
}

/**
 * Picks a unique ASCII slug derived from `base` against already configured provider slugs.
 * The first provider of a type keeps the clean type name (e.g. "openai", "codex"),
 * while additional ones become "openai-2", "codex-2", etc. so OAuth credential files never collide.
 */
export function nextAvailableSlug(base: string, existingSlugs?: Iterable<string>): string {
  const normalized = base
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^-+|-+$/g, "")
  const root = normalized && /^[a-z]/.test(normalized) ? normalized : "provider"
  const used = new Set<string>()
  for (const raw of existingSlugs ?? []) {
    const s = raw.trim().toLowerCase()
    if (s) used.add(s)
  }
  if (!used.has(root)) return root
  for (let n = 2; ; n++) {
    const candidate = `${root}-${n}`
    if (!used.has(candidate)) return candidate
  }
}

export type AcpDraft = {
  command: string
  args: string
  cwd: string
  authMethod: string
  permissions: "" | "ask" | "allow" | "deny"
  process: "" | "shared" | "per_session"
  idleTimeoutMS: string
  env: string
  modeAgent: string
  modePlan: string
  modeAsk: string
  clientFSRead: boolean
  clientFSWrite: boolean
  clientTerminal: boolean
}

export function acpDraftFromConfig(cfg?: ProviderAcpConfig): AcpDraft {
  return {
    command: cfg?.command ?? "",
    args: (cfg?.args ?? []).join("\n"),
    cwd: cfg?.cwd ?? "",
    authMethod: cfg?.authMethod ?? "",
    permissions: cfg?.permissions ?? "",
    process: cfg?.process ?? "",
    idleTimeoutMS: cfg?.idleTimeoutMS ? String(cfg.idleTimeoutMS) : "",
    env: Object.entries(cfg?.env ?? {})
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
    modeAgent: cfg?.modes?.agent ?? "",
    modePlan: cfg?.modes?.plan ?? "",
    modeAsk: cfg?.modes?.ask ?? "",
    clientFSRead: cfg?.clientFSRead ?? true,
    clientFSWrite: cfg?.clientFSWrite ?? false,
    clientTerminal: cfg?.clientTerminal ?? false,
  }
}

export function parseAcpArgs(text: string): string[] {
  const out: string[] = []
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed) continue
    out.push(trimmed)
  }
  return out
}

export function parseAcpEnv(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith("#")) continue
    const eq = trimmed.indexOf("=")
    if (eq <= 0) continue
    const key = trimmed.slice(0, eq).trim()
    const value = trimmed.slice(eq + 1)
    if (key) out[key] = value
  }
  return out
}

export function acpPayloadFromDraft(draft: AcpDraft): ProviderAcpConfig | undefined {
  const command = draft.command.trim()
  if (!command) return undefined
  const args = parseAcpArgs(draft.args)
  const env = parseAcpEnv(draft.env)
  const idle = Number.parseInt(draft.idleTimeoutMS.trim(), 10)
  const modeAgent = draft.modeAgent.trim()
  const modePlan = draft.modePlan.trim()
  const modeAsk = draft.modeAsk.trim()

  const payload: ProviderAcpConfig = { command }
  if (args.length > 0) payload.args = args
  if (Object.keys(env).length > 0) payload.env = env
  if (draft.cwd.trim()) payload.cwd = draft.cwd.trim()
  if (draft.authMethod.trim()) payload.authMethod = draft.authMethod.trim()
  if (draft.permissions) payload.permissions = draft.permissions
  if (draft.process) payload.process = draft.process
  if (Number.isFinite(idle) && idle > 0) payload.idleTimeoutMS = idle
  if (modeAgent || modePlan || modeAsk) {
    payload.modes = {
      ...(modeAgent ? { agent: modeAgent } : {}),
      ...(modePlan ? { plan: modePlan } : {}),
      ...(modeAsk ? { ask: modeAsk } : {}),
    }
  }
  if (!draft.clientFSRead) payload.clientFSRead = false
  if (draft.clientFSWrite) payload.clientFSWrite = true
  if (draft.clientTerminal) payload.clientTerminal = true
  return payload
}
