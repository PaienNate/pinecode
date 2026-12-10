import { createSignal, For, onCleanup, Show } from "solid-js"
import { Button } from "../actions/button/button"
import { reduceUpload, type UploadState } from "./upload-machine"

export type UploadFile = (folder: string, file: File, progress: (bytes: number) => void, signal: AbortSignal) => Promise<void>

export function FileUpload(props: {
  folder: string
  disabled?: boolean
  upload: UploadFile
  refresh: (folder: string) => void
  labels: { upload: string; cancel: string; done: string; cancelled: string; target: string }
}) {
  const [state, setState] = createSignal<UploadState>({ status: "idle" })
  let nextID = 0
  let controller: AbortController | undefined
  let input!: HTMLInputElement
  const dispatch = (event: Parameters<typeof reduceUpload>[1]) => setState((state) => reduceUpload(state, event))
  onCleanup(() => controller?.abort())

  async function start(files: File[]) {
    if (!files.length || state().status === "running") return
    const id = ++nextID
    const folder = props.folder
    const upload = props.upload
    const attempt = new AbortController()
    controller = attempt
    dispatch({ type: "start", id, folder, names: files.map((file) => file.name) })
    for (const [index, file] of files.entries()) {
      if (attempt.signal.aborted) break
      try {
        await upload(folder, file, (loaded) => dispatch({ type: "progress", id, index, loaded }), attempt.signal)
        dispatch({ type: "result", id, index })
        if (!attempt.signal.aborted) props.refresh(folder)
      } catch (error) {
        if (!attempt.signal.aborted) dispatch({ type: "result", id, index, error: String(error instanceof Error ? error.message : error) })
      }
    }
    if (controller === attempt) controller = undefined
  }

  const batch = () => { const current = state(); return current.status === "idle" ? undefined : current }
  return (
    <div class="flex min-w-0 flex-col gap-1">
      <div class="flex min-w-0 flex-wrap items-center gap-2">
        <input ref={input} type="file" multiple hidden onChange={(event) => {
          const files = Array.from(event.currentTarget.files ?? [])
          event.currentTarget.value = ""
          void start(files)
        }} />
        <Button size="small" class="shrink-0" disabled={props.disabled || state().status === "running"} onClick={() => input.click()}>{props.labels.upload}</Button>
        <code class="min-w-0 max-w-full truncate font-mono text-xs" title={props.labels.target}>{props.folder || "/"}</code>
        <Show when={state().status === "running"}>
          <Button size="small" onClick={() => {
            const current = state()
            if (current.status !== "running") return
            dispatch({ type: "cancel", id: current.id })
            controller?.abort()
            props.refresh(current.folder)
          }}>{props.labels.cancel}</Button>
        </Show>
      </div>
      <Show when={batch()}>{(value) => (
        <ul class="max-h-28 overflow-y-auto text-xs" data-scrollable aria-live="polite">
          <For each={value().entries}>{(entry) => (
            <li class="break-all">{entry.name} · {entry.status === "done" ? props.labels.done : entry.status === "error" ? entry.error : value().status === "cancelled" ? props.labels.cancelled : `${Math.round(entry.loaded / 1024)} KiB`}</li>
          )}</For>
        </ul>
      )}</Show>
    </div>
  )
}
