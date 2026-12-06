import { createEffect, createSignal, onCleanup, onMount, untrack, type Accessor } from "solid-js"
import { balanceApi } from "./api"
import { initialBalanceState, transition, type BalanceEvent } from "./machine"
import type { ServerSDK } from "@/runtime/server/client"

export function createBalanceController(sdk: Accessor<ServerSDK | undefined>, fetcher?: typeof fetch) {
  const [state, setState] = createSignal(initialBalanceState())
  const controllers = new Set<AbortController>()
  const dispatch = (event: BalanceEvent) => setState((current) => transition(current, event))

  const list = async (target: string) => {
    const current = sdk()
    if (!current) return
    dispatch({ type: "load", target })
    const attempt = state().attempt
    const controller = new AbortController()
    controllers.add(controller)
    try {
      const rows = (await balanceApi(current, fetcher).provider.balance.list(undefined, { signal: controller.signal }))?.data ?? []
      dispatch({ type: "listed", attempt, rows })
      if (state().phase === "ready" && state().attempt === attempt) refresh(rows.filter((row) => row.state === "unqueried" || (row.nextRefreshAt && Date.parse(row.nextRefreshAt) <= Date.now())).map((row) => row.providerID))
    } catch {
      dispatch({ type: "list.failed", attempt })
    } finally {
      controllers.delete(controller)
    }
  }

  const refresh = (ids: string[]) => {
    const current = sdk()
    if (!current) return
    const previous = state()
    dispatch({ type: "refresh", ids })
    const next = state()
    if (previous === next) return
    const attempt = next.attempt
    for (const id of next.pending.filter((item) => !previous.pending.includes(item))) {
      const controller = new AbortController()
      controllers.add(controller)
      void balanceApi(current, fetcher).provider.balance.refresh({ providerID: id }, { signal: controller.signal })
        .then((row) => { if (row) dispatch({ type: "refreshed", attempt, row }) })
        .catch(() => dispatch({ type: "failed", attempt, id }))
        .finally(() => controllers.delete(controller))
    }
  }

  createEffect(() => {
    const current = sdk()
    const target = current?.url
    if (!target) return
    for (const controller of controllers) controller.abort()
    controllers.clear()
    // untrack keeps the effect dependent on sdk() alone. list() reads and writes
    // state synchronously, and an effect that both reads and writes the same
    // signal re-runs forever: dispatch(load) makes a new state object every time.
    untrack(() => void list(target))
  })

  onMount(() => {
    const timer = setInterval(() => {
      if (document.hidden || state().phase !== "ready") return
      refresh(state().rows.filter((row) => row.state !== "disabled" && row.nextRefreshAt && Date.parse(row.nextRefreshAt) <= Date.now()).map((row) => row.providerID))
    }, 5 * 60_000)
    const onVisibility = () => {
      if (!document.hidden || state().phase !== "ready") return
      for (const controller of controllers) controller.abort()
    }
    document.addEventListener("visibilitychange", onVisibility)
    onCleanup(() => { clearInterval(timer); document.removeEventListener("visibilitychange", onVisibility) })
  })

  onCleanup(() => {
    dispatch({ type: "dispose" })
    for (const controller of controllers) controller.abort()
    controllers.clear()
  })

  return { state, refresh, retry: () => { const target = untrack(() => sdk()?.url); if (target) void list(target) } }
}
