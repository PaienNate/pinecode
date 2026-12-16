export type SessionModelSource = {
  readonly parentID?: string
  readonly model?: { readonly providerID: string; readonly id: string }
  readonly time?: { readonly updated?: number; readonly created?: number }
}

export type ProviderFallbackSource = {
  readonly id: string
  readonly defaultModel?: string
  readonly models: Readonly<Record<string, { readonly id: string }>>
}

type ModelRef = { providerID: string; modelID: string }

/**
 * Picks the most recently updated root session's model that is still valid in
 * the connected catalog (handles fresh browsers or cleared localStorage).
 */
export function latestSessionModel(
  sessions: readonly SessionModelSource[],
  valid: (model: ModelRef) => boolean,
): ModelRef | undefined {
  let best: ModelRef | undefined
  let bestTime = -1

  for (const session of sessions) {
    if (session.parentID || !session.model?.providerID || !session.model.id) continue
    const candidate = { providerID: session.model.providerID, modelID: session.model.id }

    if (!valid(candidate)) continue
    const ts = session.time?.updated ?? session.time?.created ?? 0

    if (!best || ts > bestTime) {
      best = candidate
      bestTime = ts
    }
  }

  return best
}

/**
 * Picks a fallback model across connected providers: prefers a provider that
 * explicitly configured `defaultModel` before falling back to the first model
 * of the first connected provider.
 */
export function defaultCatalogModel(
  connectedProviders: readonly ProviderFallbackSource[],
  defaults: Readonly<Record<string, string>>,
  valid: (model: ModelRef) => boolean,
): ModelRef | undefined {
  for (const provider of connectedProviders) {
    if (!provider.defaultModel) continue
    const preferredID = defaults[provider.id]

    if (!preferredID) continue
    const candidate = { providerID: provider.id, modelID: preferredID }

    if (valid(candidate)) return candidate
  }

  for (const provider of connectedProviders) {
    const preferredID = defaults[provider.id] ?? Object.values(provider.models)[0]?.id

    if (!preferredID) continue
    const candidate = { providerID: provider.id, modelID: preferredID }

    if (valid(candidate)) return candidate
  }
}
