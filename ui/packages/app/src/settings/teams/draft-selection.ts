import type { ModelSelection } from "@/providers/models/selection"
import type { useModels } from "@/providers/models/models"

type Models = Pick<ReturnType<typeof useModels>, "ready" | "listed" | "find" | "favorite" | "setVisibility">

/** ModelKey is one model as the picker speaks about it. */
export type ModelKey = { providerID: string; modelID: string; variant?: string }

/**
 * parseRef reads the stored form: "provider/model", optionally "#variant".
 *
 * The same text is what a team's config carries, so the picker and the saved file
 * agree without a second spelling.
 */
export function parseRef(raw: string): ModelKey | undefined {
  const trimmed = raw.trim()
  if (trimmed === "") return undefined

  const slash = trimmed.indexOf("/")
  if (slash <= 0) return undefined

  const providerID = trimmed.slice(0, slash)
  const rest = trimmed.slice(slash + 1)
  const hash = rest.indexOf("#")

  if (hash === -1) return rest === "" ? undefined : { providerID, modelID: rest }

  const modelID = rest.slice(0, hash)
  const variant = rest.slice(hash + 1)
  if (modelID === "") return undefined

  return variant === "" ? { providerID, modelID } : { providerID, modelID, variant }
}

/** formatRef is the stored form of a key. */
export function formatRef(key: ModelKey): string {
  return `${key.providerID}/${key.modelID}${key.variant ? `#${key.variant}` : ""}`
}

/**
 * createDraftSelection adapts one editable model reference to the contract
 * `DialogSelectModel` writes through.
 *
 * It mirrors the settings page's title-model adapter: the dialog calls `set` and
 * `variant.set` back to back inside one batch, so the writes are coalesced into
 * a single value instead of clearing a variant the reader just chose.
 */
export function createDraftSelection(
  models: Models,
  read: () => string,
  write: (value: string) => void,
): ModelSelection {
  const parsed = () => parseRef(read())

  const current = () => {
    const key = parsed()
    return key ? models.find({ providerID: key.providerID, modelID: key.modelID }) : undefined
  }

  let pending: ModelKey | undefined
  let scheduled = false

  const flush = () => {
    scheduled = false
    const next = pending
    pending = undefined
    if (next) write(formatRef(next))
  }

  const enqueue = (next: ModelKey) => {
    pending = next
    if (scheduled) return
    scheduled = true
    queueMicrotask(flush)
  }

  return {
    ready: models.ready,
    key: () => {
      const ref = parsed()
      return ref ? { providerID: ref.providerID, modelID: ref.modelID } : undefined
    },
    current,
    recent: () => [],
    favorite: {
      list: () => models.favorite.list().flatMap((key) => models.find(key) ?? []),
      toggle: models.favorite.toggle,
    },
    list: models.listed,
    cycle() {},
    set: (key) => {
      if (!key) return
      enqueue({ providerID: key.providerID, modelID: key.modelID })
    },
    // A team's seats may run any connected model, including ones hidden from the
    // coding picker: a cheap local endpoint is exactly what a member is for.
    visible: () => true,
    setVisibility: models.setVisibility,
    variant: {
      configured: () => undefined,
      current: (key) => {
        const ref = parsed()
        if (!ref) return undefined
        if (key && (key.providerID !== ref.providerID || key.modelID !== ref.modelID)) return undefined
        return ref.variant
      },
      list: () => Object.keys(current()?.variants ?? {}),
      set: (variant) => {
        const base = pending ?? parsed()
        if (!base) return
        enqueue({ providerID: base.providerID, modelID: base.modelID, variant })
      },
      cycle() {},
    },
  }
}
