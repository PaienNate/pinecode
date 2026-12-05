export type Template = { key: string; source: string; default: string; custom: boolean }
export type Editor =
  | { status: "loading" }
  | { status: "failed"; error: string }
  | {
      status: "editing" | "saving"
      items: Template[]
      selected: Template
      draft: string
      error?: string
    }

type Event =
  | { type: "edit"; draft: string }
  | { type: "select"; key: string }
  | { type: "save" }
  | { type: "saved"; item: Template }
  | { type: "failed"; error: string }

export function transition(state: Editor, event: Event): Editor {
  if (state.status === "loading" || state.status === "failed") return state
  if (state.status === "saving") {
    if (event.type === "failed") return { ...state, status: "editing", error: event.error }
    if (event.type !== "saved" || event.item.key !== state.selected.key) return state
    const selected = event.item
    return {
      status: "editing",
      selected,
      draft: selected.source,
      items: state.items.map((i) => (i.key === selected.key ? selected : i)),
    }
  }
  if (event.type === "save") return { ...state, status: "saving", error: undefined }
  if (event.type === "edit") return { ...state, draft: event.draft, error: undefined }
  if (event.type === "select") {
    const selected = state.items.find((i) => i.key === event.key)
    if (selected) return { ...state, selected, draft: selected.source, error: undefined }
  }
  return state
}
