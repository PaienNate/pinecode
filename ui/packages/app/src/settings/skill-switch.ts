import { createStore } from "solid-js/store"

// One switch per skill row. The server owns the state; a row only reports that its
// request is in flight, so a second click cannot race the first.

export type SkillSwitchApi = {
  enable: (input: { name: string }) => Promise<unknown>
  disable: (input: { name: string }) => Promise<unknown>
}

export function createSkillSwitch(input: {
  api: SkillSwitchApi
  /** Reads the list again after a switch; the event stream may not name every location. */
  refresh: () => void
  /** Reports a rejected switch, which leaves the list as it was. */
  failed: (error: unknown) => void
}) {
  const [pending, setPending] = createStore<Record<string, boolean>>({})

  const busy = (name: string) => pending[name] === true

  const set = (name: string, enabled: boolean) => {
    if (busy(name)) return
    setPending(name, true)

    const call = enabled ? input.api.enable({ name }) : input.api.disable({ name })

    void call
      .then(() => input.refresh())
      .catch(input.failed)
      .finally(() => setPending(name, false))
  }

  return { busy, set }
}
