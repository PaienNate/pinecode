import { createEffect, createSignal, on, onCleanup, type Accessor } from "solid-js"
import { useParams } from "@solidjs/router"
import { base64Encode } from "@opencode/util/encode"
import { useComposerState } from "@/composer/persistence"
import { extractPromptContext, extractPromptFromMessage } from "@/composer/prompt"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { useData } from "@/runtime/server/current"
import { showToast } from "@/shell/notifications/toast"
import { useWorkspaceLocation } from "@/workspaces/location"
import {
  createSessionTreeState,
  selectSessionTreeView,
  transitionSessionTree,
  type SessionTreeBoundary,
  type SessionTreeEffect,
  type SessionTreeEvent,
  type SessionTreeTarget,
} from "./tree-machine"

export type SessionTreeControllerOptions =
  | { readonly surface: "inline" }
  | { readonly surface: "dialog"; readonly closing: Accessor<boolean>; readonly onClose: () => void }

/**
 * Forks a session, whole or before one of its prompts. A fork before a prompt keeps the history above it, opens, and
 * has the prompt back in its composer to edit and send; a full fork keeps every message and opens with an empty
 * composer. One fork runs at a time; `fork` resolves to whether it opened.
 */
export function createSessionTreeController(options: SessionTreeControllerOptions) {
  const params = useParams()
  const data = useData()
  const serverSDK = useServerSDK()
  const location = useWorkspaceLocation()
  const prompt = useComposerState()
  const language = useLanguage()
  const [machine, setMachine] = createSignal(createSessionTreeState(options.surface))

  const runs = new Map<
    number,
    { controller: AbortController; timer: ReturnType<typeof setTimeout>; done: PromiseWithResolvers<boolean> }
  >()

  const dispatch = (event: SessionTreeEvent) => {
    const next = transitionSessionTree(machine(), event)

    if (next.state !== machine()) setMachine(next.state)
    next.effects.forEach((effect) =>
      Promise.try(() => run(effect)).catch((cause: unknown) => console.error("[fork]", cause)),
    )
  }

  // Ends the run's bookkeeping; the run's own result arrives later, if at all, and the machine drops it.
  const settle = (attempt: number, opened: boolean) => {
    const entry = runs.get(attempt)

    if (!entry) return
    runs.delete(attempt)
    clearTimeout(entry.timer)
    entry.done.resolve(opened)

    return entry
  }

  const run = (effect: SessionTreeEffect) => {
    if (effect.type === "fork.start") {
      const controller = new AbortController()
      runs.set(effect.attempt, {
        controller,
        timer: setTimeout(() => dispatch({ type: "fork.timed-out", attempt: effect.attempt }), effect.timeoutMs),
        done: Promise.withResolvers<boolean>(),
      })
      const select = async () => {
        const sessionID = effect.sessionID
        const info = data.session.get(sessionID)
        if (!info) throw new Error(language.t("common.requestFailed"))
        const options = { signal: controller.signal }
        const target = effect.target
        if (target.type === "node") {
          await serverSDK.api.session.tree.select({ sessionID, entryID: target.entryID, expectedLeaf: target.expectedLeaf }, options)
        } else {
          const tree = await serverSDK.api.session.tree.get({ sessionID }, options)
          const node = tree.nodes.find((entry) => entry.messageID === target.messageID)
          if (!node) throw new Error(language.t("common.requestFailed"))
          await serverSDK.api.session.tree.select({ sessionID, entryID: node.parentID, expectedLeaf: tree.leafID }, options)
        }
        await data.session.message.resetBranch(sessionID)
        return info
      }
      void select().then(
          (session) => dispatch({ type: "fork.succeeded", attempt: effect.attempt, session }),
          (cause: unknown) =>
            dispatch({
              type: "fork.failed",
              attempt: effect.attempt,
              message: cause instanceof Error ? cause.message : String(cause),
            }),
        )

      return
    }

    if (effect.type === "fork.cancel") return settle(effect.attempt, false)?.controller.abort()

    if (effect.type === "fork.open") {

      if (effect.draft) {
        const target = prompt.capture({ dir: base64Encode(effect.session.location.directory), id: effect.session.id })
        target.set(effect.draft.prompt)
        target.context.replace([...effect.draft.context])
      }

      settle(effect.attempt, true)

      return
    }

    if (effect.type === "dialog.close") return options.surface === "dialog" ? options.onClose() : undefined

    settle(effect.attempt, false)
    showToast({ title: language.t("common.requestFailed"), description: effect.message })
  }

  const boundary = (sessionID: string, target: SessionTreeTarget): SessionTreeBoundary | undefined => {
    if (target.type === "node") return target
    const message = data.session.message.get(sessionID, target.messageID)

    if (message?.type !== "user") return undefined

    // The prompt's paths are relative to the session it was sent in.
    const directory = data.session.get(sessionID)?.location.directory ?? location().directory
    const context = extractPromptContext(message, { directory })

    return {
      type: "before",
      messageID: target.messageID,
      draft: {
        prompt: extractPromptFromMessage(message, {
          directory,
          attachmentName: language.t("common.attachment"),
          sessionTitle: (id) => data.session.get(id)?.title,
        }),
        context: [...context.comments, ...context.files],
      },
    }
  }

  const fork = (input: { sessionID: string; target: SessionTreeTarget }) => {
    const resolved = boundary(input.sessionID, input.target)

    if (!resolved) return Promise.resolve(false)
    const before = machine()

    dispatch({ type: "fork.requested", sessionID: input.sessionID, boundary: resolved })
    const after = machine()

    if (after === before || after.status !== "forking") return Promise.resolve(false)

    return runs.get(after.attempt)?.done.promise ?? Promise.resolve(false)
  }

  createEffect(
    on(
      () => params.id,
      () => dispatch({ type: "session.changed" }),
      { defer: true },
    ),
  )

  if (options.surface === "dialog") {
    createEffect(() => {
      if (options.closing()) dispatch({ type: "disposed" })
    })
  }

  onCleanup(() => dispatch({ type: "disposed" }))

  return {
    fork,
    view: () => selectSessionTreeView(machine()),
  }
}

/** The timeline's "Fork from here", resolving to whether the fork opened. */
export function useSessionTree() {
  const controller = createSessionTreeController({ surface: "inline" })

  return (input: { sessionID: string; messageID: string }) =>
    controller.fork({ sessionID: input.sessionID, target: { type: "before", messageID: input.messageID } })
}
