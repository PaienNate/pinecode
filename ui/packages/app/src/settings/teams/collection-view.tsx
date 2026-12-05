import { createSignal, Match, onCleanup, Switch } from "solid-js"
import { Button } from "@opencode/ui/button"
import { useLanguage } from "@/runtime/i18n/language"
import { transitionCollection, type Collection } from "./collection"

export function createTeamCollection<T>(read: (signal: AbortSignal) => Promise<T[]>) {
  const [state, setState] = createSignal<Collection<T>>({ type: "idle" })
  const abort = () => {
    const current = state()
    if (current.type === "loading") current.request.abort()
  }
  onCleanup(abort)
  const load = async () => {
    abort()
    const request = new AbortController()
    setState((current) => transitionCollection(current, { type: "load", request }))
    try {
      const values = await read(AbortSignal.any([request.signal, AbortSignal.timeout(20_000)]))
      setState((current) => transitionCollection(current, { type: "ready", request, values }))
    } catch {
      setState((current) => transitionCollection(current, { type: "failed", request }))
    }
  }
  return { state, load }
}

export function TeamCollectionStatus(props: { type: Collection<unknown>["type"]; retry: () => void }) {
  const language = useLanguage()
  return (
    <Switch>
      <Match when={props.type === "failed"}>
        <div class="flex flex-wrap items-center gap-2 text-13-regular" role="alert">
          <span>{language.t("settings.teams.loadFailed")}</span>
          <Button size="small" variant="ghost-muted" onClick={props.retry}>{language.t("settings.teams.retry")}</Button>
        </div>
      </Match>
      <Match when={props.type !== "ready"}>
        <p class="text-13-regular text-v2-text-text-muted" role="status">{language.t("common.loading")}{language.t("common.loading.ellipsis")}</p>
      </Match>
    </Switch>
  )
}
