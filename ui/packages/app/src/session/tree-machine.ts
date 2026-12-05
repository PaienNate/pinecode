import type { SessionInfo } from "@opencode/client/promise"
import type { ContextItem, Prompt } from "@/composer/schema"

export const TREE_TIMEOUT_MS = 30_000

/**
 * `dialog` is the /tree picker and closes after selection; `inline` can select again after it settles.
 */
export type SessionTreeSurface = "dialog" | "inline"

/** The prompt and context to restore when selecting before a user message. */
export type SessionTreeDraft = {
  readonly prompt: Prompt
  readonly context: readonly ContextItem[]
}

/** A tree node (including the root), or the parent of a user message. */
export type SessionTreeTarget = { readonly type: "node"; readonly entryID: string; readonly expectedLeaf: string } | { readonly type: "before"; readonly messageID: string }

/** A resolved selection with the draft to restore, if any. */
export type SessionTreeBoundary =
  | { readonly type: "node"; readonly entryID: string; readonly expectedLeaf: string }
  | { readonly type: "before"; readonly messageID: string; readonly draft: SessionTreeDraft }

export type SessionTreeState =
  | { readonly status: "idle"; readonly surface: SessionTreeSurface; readonly attempt: number }
  | {
      readonly status: "selecting"
      readonly surface: SessionTreeSurface
      readonly attempt: number
      readonly sessionID: string
      readonly boundary: SessionTreeBoundary
    }
  | { readonly status: "closed"; readonly surface: SessionTreeSurface; readonly attempt: number }

export type SessionTreeEvent =
  | {
      readonly type: "selection.requested"
      readonly sessionID: string
      readonly boundary: SessionTreeBoundary
    }
  | { readonly type: "selection.succeeded"; readonly attempt: number; readonly session: SessionInfo }
  | { readonly type: "selection.failed"; readonly attempt: number; readonly message: string }
  | { readonly type: "selection.timed-out"; readonly attempt: number }
  /** The route moved to another session. */
  | { readonly type: "session.changed" }
  /** The dialog started closing, or the owner was disposed. */
  | { readonly type: "disposed" }

export type SessionTreeEffect =
  | {
      readonly type: "selection.start"
      readonly attempt: number
      readonly sessionID: string
      readonly target: SessionTreeTarget
      readonly timeoutMs: number
    }
  /** Ends a run nobody waits for any more: aborts its request and resolves its caller with false. */
  | { readonly type: "selection.cancel"; readonly attempt: number }
  | {
      readonly type: "selection.apply"
      readonly attempt: number
      readonly session: SessionInfo
      readonly draft: SessionTreeDraft | undefined
    }
  | { readonly type: "selection.fail"; readonly attempt: number; readonly message?: string }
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
    // The picker lists the previous session's nodes, so it goes with that session.
    if (state.surface === "dialog") {
      return {
        state: { status: "closed", surface: state.surface, attempt: state.attempt },
        effects: [...cancel(state), { type: "dialog.close" }],
      }
    }

    if (state.status === "idle") return unchanged(state)

    return { state: { status: "idle", surface: state.surface, attempt: state.attempt }, effects: cancel(state) }
  }

  if (event.type === "selection.requested") {
    // One selection at a time: a second Enter, click or row waits for the first to settle.
    if (state.status !== "idle") return unchanged(state)
    const attempt = state.attempt + 1

    return {
      state: {
        status: "selecting",
        surface: state.surface,
        attempt,
        sessionID: event.sessionID,
        boundary: event.boundary,
      },
      effects: [
        {
          type: "selection.start",
          attempt,
          sessionID: event.sessionID,
          target: treeTarget(event.boundary),
          timeoutMs: TREE_TIMEOUT_MS,
        },
      ],
    }
  }

  if (state.status !== "selecting" || event.attempt !== state.attempt) return unchanged(state)

  const idle: SessionTreeState = { status: "idle", surface: state.surface, attempt: state.attempt }

  if (event.type === "selection.succeeded") {
    const open: SessionTreeEffect = {
      type: "selection.apply",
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

  if (event.type === "selection.failed") {
    return { state: idle, effects: [{ type: "selection.fail", attempt: state.attempt, message: event.message }] }
  }

  return {
    state: idle,
    effects: [
      { type: "selection.cancel", attempt: state.attempt },
      { type: "selection.fail", attempt: state.attempt },
    ],
  }
}

export function selectSessionTreeView(state: SessionTreeState) {
  return {
    disabled: state.status !== "idle",
    pending: state.status === "selecting" ? treeTarget(state.boundary) : undefined,
  }
}

function treeTarget(boundary: SessionTreeBoundary): SessionTreeTarget {
  return boundary.type === "before" ? { type: "before", messageID: boundary.messageID } : boundary
}

function cancel(state: SessionTreeState): SessionTreeEffect[] {
  return state.status === "selecting" ? [{ type: "selection.cancel", attempt: state.attempt }] : []
}

function unchanged(state: SessionTreeState): SessionTreeTransition {
  return { state, effects: [] }
}
