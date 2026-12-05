export function visibilityTargets<T extends { provider: { id: string } }>(
  models: readonly T[], providerID: string, free: boolean, isFree: (model: T) => boolean,
) {
  return models.filter((model) => free ? isFree(model) : model.provider.id === providerID && !isFree(model))
}
