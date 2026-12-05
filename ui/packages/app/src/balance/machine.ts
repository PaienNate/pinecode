import type { ProviderBalance } from "@opencode/client/heyapi"

export type BalanceState = {
  phase: "idle" | "loading" | "ready" | "failed" | "disposed"
  target?: string
  attempt: number
  rows: ProviderBalance[]
  pending: string[]
}
export type BalanceEvent =
  | { type: "load"; target: string }
  | { type: "listed"; attempt: number; rows: ProviderBalance[] }
  | { type: "list.failed"; attempt: number }
  | { type: "refresh"; ids: string[] }
  | { type: "refreshed"; attempt: number; row: ProviderBalance }
  | { type: "failed"; attempt: number; id: string }
  | { type: "dispose" }

export const initialBalanceState = (): BalanceState => ({ phase: "idle", attempt: 0, rows: [], pending: [] })

export function transition(state: BalanceState, event: BalanceEvent): BalanceState {
  if (event.type === "dispose") return state.phase === "disposed" ? state : { ...state, phase: "disposed", attempt: state.attempt + 1, pending: [] }
  if (state.phase === "disposed") return state
  if (event.type === "load") return { phase: "loading", target: event.target, attempt: state.attempt + 1, rows: [], pending: [] }
  if (event.type === "listed" || event.type === "list.failed") {
    if (state.phase !== "loading" || event.attempt !== state.attempt) return state
    return { ...state, phase: event.type === "listed" ? "ready" : "failed", rows: event.type === "listed" ? event.rows : state.rows }
  }
  if (event.type === "refresh") {
    if (state.phase !== "ready") return state
    const ids = event.ids.filter((id) => state.rows.some((row) => row.providerID === id) && !state.pending.includes(id))
    return ids.length ? { ...state, pending: [...state.pending, ...ids] } : state
  }
  if (event.attempt !== state.attempt || !state.pending.includes(event.type === "failed" ? event.id : event.row.providerID)) return state
  const id = event.type === "failed" ? event.id : event.row.providerID
  return { ...state, pending: state.pending.filter((item) => item !== id), rows: event.type === "refreshed" ? state.rows.map((row) => row.providerID === id ? event.row : row) : state.rows }
}
