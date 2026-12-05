export type Collection<T> =
  | { type: "idle" }
  | { type: "loading"; request: AbortController }
  | { type: "failed" }
  | { type: "ready"; values: T[] }

type Event<T> =
  | { type: "load" | "failed"; request: AbortController }
  | { type: "ready"; request: AbortController; values: T[] }

export function transitionCollection<T>(state: Collection<T>, event: Event<T>): Collection<T> {
  if (event.type === "load") return { type: "loading", request: event.request }
  if (state.type !== "loading" || state.request !== event.request || event.request.signal.aborted) return state
  return event.type === "ready" ? { type: "ready", values: event.values } : { type: "failed" }
}

export const collectionValues = <T>(state: Collection<T> | undefined): T[] => state?.type === "ready" ? state.values : []
