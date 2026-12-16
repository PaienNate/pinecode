import { createSignal, For, onCleanup, onMount, Show } from "solid-js"
import { Button } from "../actions/button/button"
import { reduceUpload, type UploadState } from "./upload-machine"

export type UploadFile = (folder: string, file: File, progress: (bytes: number) => void, signal: AbortSignal) => Promise<void>

export type FileUploadHandle = {
  uploadFiles: (files: File[], targetFolder?: string) => Promise<void>
}

function hasDroppedFiles(event: DragEvent): boolean {
  const types = event.dataTransfer?.types
  return Boolean(types && Array.from(types).includes("Files"))
}

export function FileUpload(props: {
  folder: string
  disabled?: boolean
  upload: UploadFile
  refresh: (folder: string) => void
  onRegister?: (handle: FileUploadHandle) => void
  labels: { upload: string; cancel: string; done: string; cancelled: string; target: string; dropHint?: string }
}) {
  const [state, setState] = createSignal<UploadState>({ status: "idle" })
  const [dragOver, setDragOver] = createSignal(false)
  let nextID = 0
  let controller: AbortController | undefined
  let input!: HTMLInputElement
  const dispatch = (event: Parameters<typeof reduceUpload>[1]) => setState((state) => reduceUpload(state, event))
  onCleanup(() => controller?.abort())

  async function start(files: File[], targetFolder?: string) {
    if (!files.length || props.disabled || state().status === "running") return
    const id = ++nextID
    const folder = targetFolder ?? props.folder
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

  onMount(() => {
    props.onRegister?.({ uploadFiles: start })
  })

  const batch = () => { const current = state(); return current.status === "idle" ? undefined : current }
  return (
    <div
      class="flex min-w-0 flex-col gap-1 rounded-md border border-dashed p-1.5 transition-colors"
      classList={{
        "border-v2-state-border-info bg-v2-state-bg-info": dragOver(),
        "border-v2-border-border-muted bg-transparent": !dragOver(),
      }}
      onDragOver={(event) => {
        if (props.disabled || !hasDroppedFiles(event)) return
        event.preventDefault()
        event.stopPropagation()
        if (event.dataTransfer) event.dataTransfer.dropEffect = "copy"
        setDragOver(true)
      }}
      onDragLeave={(event) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) return
        setDragOver(false)
      }}
      onDrop={(event) => {
        if (props.disabled || !hasDroppedFiles(event)) return
        event.preventDefault()
        event.stopPropagation()
        setDragOver(false)
        const files = Array.from(event.dataTransfer?.files ?? [])
        void start(files)
      }}
    >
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
      <Show when={props.labels.dropHint && !batch()}>
        <div class="text-11-regular text-v2-text-text-faint">{props.labels.dropHint}</div>
      </Show>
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
