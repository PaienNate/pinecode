import type { ProviderModel } from "@opencode/client/heyapi"

export type ProbeState =
  | { type: "idle" }
  | { type: "running"; request: AbortController }
  | { type: "failed"; error?: string }
  | { type: "ready"; models: ProviderModel[] }
  | { type: "disposed" }

export type ProbeEvent =
  | { type: "start"; request: AbortController }
  | { type: "reset" | "dispose" }
  | { type: "success"; request: AbortController; models: ProviderModel[] }
  | { type: "failure"; request: AbortController; error?: string }

export function transitionProbe(state: ProbeState, event: ProbeEvent): ProbeState {
  if (state.type === "disposed") return state
  if (event.type === "dispose") return { type: "disposed" }
  if (event.type === "reset") return state.type === "idle" ? state : { type: "idle" }
  if (event.type === "start") return state.type === "running" ? state : { type: "running", request: event.request }
  if (state.type !== "running" || !("request" in event) || state.request !== event.request) return state
  if (event.type === "success") return { type: "ready", models: event.models }
  return { type: "failed", error: event.error }
}
