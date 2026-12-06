type Entry = { name: string } & ({ status: "pending"; loaded: number } | { status: "done" } | { status: "error"; error: string })

export type UploadState =
  | { status: "idle" }
  | { status: "running" | "cancelled" | "complete"; id: number; folder: string; entries: Entry[] }

type Event =
  | { type: "start"; id: number; folder: string; names: string[] }
  | { type: "progress"; id: number; index: number; loaded: number }
  | { type: "result"; id: number; index: number; error?: string }
  | { type: "cancel"; id: number }

export function reduceUpload(state: UploadState, event: Event): UploadState {
  if (event.type === "start") {
    if (state.status === "running" || !event.names.length) return state
    return { status: "running", id: event.id, folder: event.folder, entries: event.names.map((name) => ({ name, status: "pending", loaded: 0 })) }
  }
  if (state.status !== "running" || state.id !== event.id) return state
  if (event.type === "cancel") return { ...state, status: "cancelled" }
  const entry = state.entries[event.index]
  if (!entry || entry.status !== "pending") return state
  const next: Entry = event.type === "progress" ? { ...entry, loaded: event.loaded } : event.error === undefined
    ? { name: entry.name, status: "done" } : { name: entry.name, status: "error", error: event.error }
  const entries = state.entries.with(event.index, next)
  return { ...state, entries, status: entries.some((entry) => entry.status === "pending") ? "running" : "complete" }
}
