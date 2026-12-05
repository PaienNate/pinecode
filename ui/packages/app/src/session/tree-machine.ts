import type { SessionInfo } from "@opencode/client/promise"
import type { ContextItem, Prompt } from "@/composer/schema"

export const TREE_TIMEOUT_MS = 30_000

/**
 * `dialog` is the /fork picker, which closes once its fork opens and stays disabled through its exit animation;
 * `inline` is the timeline's "Fork from here", which can fork again once one opens.
 */
export type SessionTreeSurface = "dialog" | "inline"

/** The composer content the fork gets back: the prompt it was forked before, and that prompt's context. */
export type SessionTreeDraft = {
  readonly prompt: Prompt
  readonly context: readonly ContextItem[]
}

/** What a fork keeps: the whole history, or the history above one of its prompts. */
export type SessionTreeTarget = { readonly type: "node"; readonly entryID: string; readonly expectedLeaf: string } | { readonly type: "before"; readonly messageID: string }

/** A fork's target with what its composer gets back: nothing for the whole history, the prompt for a prompt's fork. */
export type SessionTreeBoundary =
  | { readonly type: "node"; readonly entryID: string; readonly expectedLeaf: string }
  | { readonly type: "before"; readonly messageID: string; readonly draft: SessionTreeDraft }

export type SessionTreeState =
  | { readonly status: "idle"; readonly surface: SessionTreeSurface; readonly attempt: number }
  | {
      readonly status: "forking"
      readonly surface: SessionTreeSurface
      readonly attempt: number
      readonly sessionID: string
      readonly boundary: SessionTreeBoundary
    }
  | { readonly status: "closed"; readonly surface: SessionTreeSurface; readonly attempt: number }

export type SessionTreeEvent =
  | {
      readonly type: "fork.requested"
      readonly sessionID: string
      readonly boundary: SessionTreeBoundary
    }
  | { readonly type: "fork.succeeded"; readonly attempt: number; readonly session: SessionInfo }
  | { readonly type: "fork.failed"; readonly attempt: number; readonly message: string }
  | { readonly type: "fork.timed-out"; readonly attempt: number }
  /** The route moved to another session. */
  | { readonly type: "session.changed" }
  /** The dialog started closing, or the owner was disposed. */
  | { readonly type: "disposed" }

export type SessionTreeEffect =
  | {
      readonly type: "fork.start"
      readonly attempt: number
      readonly sessionID: string
      /** The prompt the fork ends before, or undefined to copy the full history. */
      readonly target: SessionTreeTarget
      readonly timeoutMs: number
    }
  /** Ends a run nobody waits for any more: aborts its request and resolves its caller with false. */
  | { readonly type: "fork.cancel"; readonly attempt: number }
  | {
      readonly type: "fork.open"
      readonly attempt: number
      readonly session: SessionInfo
      readonly draft: SessionTreeDraft | undefined
    }
  | { readonly type: "fork.fail"; readonly attempt: number; readonly message?: string }
  | { readonly type: "dialog.close" }

export type SessionTreeTransition = {
  readonly state: SessionTreeState
  readonly effects: readonly SessionTreeEffect[]
}

export function createSessionTreeState(surface: SessionTreeSurface): SessionTreeState {
  return { status: "idle", surface, attempt: 0 }
}

export function transitionSessionTree(state: SessionTreeState, event: SessionTreeEvent): SessionTreeTransition {
  if (state.status === "closed") return unchanged(state)

  if (event.type === "disposed") {
    return {
      state: { status: "closed", surface: state.surface, attempt: state.attempt },
      effects: cancel(state),
    }
  }

  if (event.type === "session.changed") {
    // The picker lists the previous session's prompts, so it goes with that session.
    if (state.surface === "dialog") {
      return {
        state: { status: "closed", surface: state.surface, attempt: state.attempt },
        effects: [...cancel(state), { type: "dialog.close" }],
      }
    }

    if (state.status === "idle") return unchanged(state)

    return { state: { status: "idle", surface: state.surface, attempt: state.attempt }, effects: cancel(state) }
  }

  if (event.type === "fork.requested") {
    // One fork at a time: a second Enter, click or row waits for the first to settle.
    if (state.status !== "idle") return unchanged(state)
    const attempt = state.attempt + 1

    return {
      state: {
        status: "forking",
        surface: state.surface,
        attempt,
        sessionID: event.sessionID,
        boundary: event.boundary,
      },
      effects: [
        {
          type: "fork.start",
          attempt,
          sessionID: event.sessionID,
          target: treeTarget(event.boundary),
          timeoutMs: TREE_TIMEOUT_MS,
        },
      ],
    }
  }

  if (state.status !== "forking" || event.attempt !== state.attempt) return unchanged(state)

  const idle: SessionTreeState = { status: "idle", surface: state.surface, attempt: state.attempt }

  if (event.type === "fork.succeeded") {
    const open: SessionTreeEffect = {
      type: "fork.open",
      attempt: state.attempt,
      session: event.session,
      draft: state.boundary.type === "before" ? state.boundary.draft : undefined,
    }

    if (state.surface === "inline") return { state: idle, effects: [open] }

    return {
      state: { status: "closed", surface: state.surface, attempt: state.attempt },
      effects: [open, { type: "dialog.close" }],
    }
  }

  if (event.type === "fork.failed") {
    return { state: idle, effects: [{ type: "fork.fail", attempt: state.attempt, message: event.message }] }
  }

  return {
    state: idle,
    effects: [
      { type: "fork.cancel", attempt: state.attempt },
      { type: "fork.fail", attempt: state.attempt },
    ],
  }
}

export function selectSessionTreeView(state: SessionTreeState) {
  return {
    disabled: state.status !== "idle",
    pending: state.status === "forking" ? treeTarget(state.boundary) : undefined,
  }
}

function treeTarget(boundary: SessionTreeBoundary): SessionTreeTarget {
  return boundary.type === "before" ? { type: "before", messageID: boundary.messageID } : boundary
}

function cancel(state: SessionTreeState): SessionTreeEffect[] {
  return state.status === "forking" ? [{ type: "fork.cancel", attempt: state.attempt }] : []
}

function unchanged(state: SessionTreeState): SessionTreeTransition {
  return { state, effects: [] }
}
