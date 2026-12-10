import { createEffect, createMemo, on } from "solid-js"
import { useData } from "@/runtime/server/current"
import { useWorkspaceLocation } from "@/workspaces/location"
import { useServerSDK } from "@/runtime/server/client"

// The config schema types an agent's `model` object loosely; the server writes
// `id` (contract.ModelRef), while older fixtures may use `model`.
type ConfigModelRef = { providerID: string; id?: string; model?: string; variant?: string }

export function useConfiguredModel() {
  const data = useData()
  const location = useWorkspaceLocation()
  const server = useServerSDK()
  createEffect(
    on(
      () => [location().directory, server.connection.status()] as const,
      ([directory]) => {
        void data.location.config.sync({ directory }).catch(() => undefined)
      },
    ),
  )
  const documents = () => data.location.config.list({ directory: location().directory })

  const model = createMemo(() => {
    const entry = documents()?.findLast((entry) => entry.type === "document" && entry.info.model !== undefined)
    const model = entry?.type === "document" ? entry.info.model : undefined

    if (!model) return

    if (typeof model !== "string") {
      const ref = model as ConfigModelRef
      const rawID = ref.id ?? ref.model ?? ""
      if (!rawID) return
      const modelID = ref.providerID && rawID.startsWith(`${ref.providerID}/`) ? rawID : `${ref.providerID}/${rawID}`
      return { providerID: ref.providerID, modelID, variant: ref.variant }
    }
    const trimmed = model.trim()
    const hash = trimmed.indexOf("#")
    const base = hash === -1 ? trimmed : trimmed.slice(0, hash)
    const variant = hash === -1 ? undefined : trimmed.slice(hash + 1) || undefined
    const slash = base.indexOf("/")
    if (slash <= 0) return

    return { providerID: base.slice(0, slash), modelID: base, variant }
  })

  return Object.assign(model, { ready: () => documents() !== undefined })
}
