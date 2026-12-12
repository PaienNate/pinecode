import { onCleanup } from "solid-js"
import {
  createSoundPreviewState,
  transitionSoundPreview,
  type SoundPreviewEffect,
  type SoundPreviewEvent,
} from "./sound-preview-machine"

type ShellOption = {
  path: string
  name: string
  acceptable: boolean
  portable?: boolean
}

export type ShellHostOS = "windows" | "darwin" | "linux"

export function resolveShellHostOS(os: string | undefined, shells: readonly ShellOption[]): ShellHostOS {
  const normalized = os?.trim().toLowerCase()
  if (normalized === "windows" || normalized === "win32") return "windows"
  if (normalized === "darwin" || normalized === "macos") return "darwin"
  if (normalized === "linux") return "linux"

  if (shells.some((shell) => /^[a-zA-Z]:[\\/]|\.exe$/i.test(shell.path))) {
    return "windows"
  }
  return "linux"
}

type ShellSelectOption = {
  id: string
  value: string
  name: string
  path: string
  terminalOnly: boolean
  portable: boolean
}

export function createShellOptions(input: { shells: ShellOption[]; current: string | undefined }) {
  const counts = input.shells.reduce((result, shell) => {
    result.set(shell.name, (result.get(shell.name) ?? 0) + 1)

    return result
  }, new Map<string, number>())

  const options: ShellSelectOption[] = [
    { id: "auto", value: "", name: "", path: "", terminalOnly: false, portable: false },
    ...input.shells.map((shell) => {
      const ambiguous = (counts.get(shell.name) ?? 0) > 1
      const name = ambiguous ? shell.path : shell.name

      return {
        id: shell.path,
        value: ambiguous ? shell.path : shell.name,
        name,
        path: shell.path,
        terminalOnly: !shell.acceptable,
        portable: Boolean(shell.portable),
      }
    }),
  ]

  if (input.current && !options.some((option) => option.value === input.current)) {
    options.push({
      id: input.current,
      value: input.current,
      name: input.current,
      path: input.current,
      terminalOnly: false,
      portable: false,
    })
  }

  return options
}

export function createSoundPreviewController(player: (id: string | undefined) => Promise<(() => void) | undefined>) {
  let state = createSoundPreviewState()
  let timer: ReturnType<typeof setTimeout> | undefined

  const dispatch = (event: SoundPreviewEvent) => {
    const next = transitionSoundPreview(state, event)
    state = next.state
    next.effects.forEach(run)
  }

  const run = (effect: SoundPreviewEffect) => {
    if (effect.type === "timer.start") {
      clearTimeout(timer)
      timer = setTimeout(
        () =>
          dispatch(
            effect.kind === "debounce"
              ? { type: "debounce.elapsed", attempt: effect.attempt }
              : { type: "load.timed-out", attempt: effect.attempt },
          ),
        effect.delayMs,
      )

      return
    }

    if (effect.type === "timer.stop") {
      clearTimeout(timer)
      timer = undefined

      return
    }

    if (effect.type === "audio.load") {
      void Promise.try(() => player(effect.id)).then(
        (active) => dispatch({ type: "load.succeeded", attempt: effect.attempt, active }),
        () => dispatch({ type: "load.failed", attempt: effect.attempt }),
      )

      return
    }

    effect.active()
  }

  onCleanup(() => dispatch({ type: "disposed" }))

  return {
    play: (id: string | undefined) => dispatch({ type: "play.requested", id }),
    stop: () => dispatch({ type: "stop.requested" }),
  }
}
