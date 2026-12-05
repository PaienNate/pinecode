// The lifecycle of the MCP server editor: one dialog, one declaration, one attempt at a time.
//
// Every async result carries the attempt it belongs to, so a read or a save that lands after the
// reader moved on is dropped instead of overwriting what is on screen. `saving` also takes a new
// attempt, so a retried save never accepts the previous one's late answer.

import type { McpServerDetail, McpServerSetBody, McpToolInfo } from "@opencode/client/promise"
import {
  blankDraft,
  bodyFromDraft,
  draftFromDetail,
  draftIssues,
  type McpEditorDraft,
  type McpEditorIssue,
  type McpEditorTarget,
  type McpScope,
} from "./editor"

/** What the read gave the form besides the draft itself; a declaration not on disk yet has read nothing. */
export type McpEditorBasis = {
  readonly tools: readonly McpToolInfo[]
  /** The declaration's fingerprint when it was read, which the save hands back as its basis. */
  readonly fingerprint: string | undefined
}

export type McpEditorState =
  /** Nothing is open. `issued` is the last attempt handed out, so reopening never reuses one. */
  | { readonly status: "closed"; readonly issued: number }
  | { readonly status: "loading"; readonly attempt: number; readonly target: McpEditorTarget }
  | {
      readonly status: "ready"
      readonly attempt: number
      readonly target: McpEditorTarget
      readonly basis: McpEditorBasis
      readonly draft: McpEditorDraft
      /** The reader changed the draft; an untouched declaration has nothing to write back. */
      readonly dirty: boolean
      /** Shown under the fields, empty until a save is refused for them. */
      readonly issues: readonly McpEditorIssue[]
    }
  | {
      readonly status: "saving"
      readonly attempt: number
      readonly target: McpEditorTarget
      readonly basis: McpEditorBasis
      readonly draft: McpEditorDraft
    }
  /** A read that failed: there is no draft, so the dialog offers Retry rather than a form. */
  | {
      readonly status: "failed"
      readonly phase: "load"
      readonly attempt: number
      readonly target: McpEditorTarget
      readonly message: string
    }
  /**
   * A save that failed: the draft stays, so the reader does not lose typing. `conflict` marks the
   * declaration having changed on disk, where the same write would only be refused again.
   */
  | {
      readonly status: "failed"
      readonly phase: "save"
      readonly attempt: number
      readonly target: McpEditorTarget
      readonly basis: McpEditorBasis
      readonly draft: McpEditorDraft
      readonly message: string
      readonly conflict: boolean
    }
  | { readonly status: "saved"; readonly attempt: number }

export type McpEditorEvent =
  /** The dialog opened for a target; a new target reads nothing and is ready at once. */
  | { readonly type: "opened"; readonly target: McpEditorTarget }
  | { readonly type: "load.succeeded"; readonly attempt: number; readonly detail: McpServerDetail }
  | { readonly type: "load.failed"; readonly attempt: number; readonly message: string }
  | { readonly type: "draft.changed"; readonly draft: McpEditorDraft }
  | { readonly type: "save.requested" }
  | { readonly type: "save.succeeded"; readonly attempt: number }
  | { readonly type: "save.failed"; readonly attempt: number; readonly message: string; readonly conflict: boolean }
  /** Read the declaration again, discarding the draft that no longer has a basis on disk. */
  | { readonly type: "retry.requested" }
  | { readonly type: "close.requested" }
  | { readonly type: "disposed" }

export type McpEditorEffect =
  | { readonly type: "load"; readonly attempt: number; readonly server: string }
  | {
      readonly type: "save"
      readonly attempt: number
      readonly server: string
      /** The file the declaration is written to: the scope it is read from decides it. */
      readonly scope: McpScope
      /** Absent for a declaration that is not on disk yet, which the contract accepts as a create. */
      readonly fingerprint: string | undefined
      readonly body: McpServerSetBody
    }
  /** The declaration was written; the list behind the dialog reads it again. */
  | { readonly type: "refresh" }
  | { readonly type: "close" }

export type McpEditorTransition = {
  readonly state: McpEditorState
  readonly effects: readonly McpEditorEffect[]
}

export const INITIAL_MCP_EDITOR_STATE: McpEditorState = Object.freeze({ status: "closed", issued: 0 })

const NONE: readonly McpEditorEffect[] = Object.freeze([])

const CLOSED = (issued: number): McpEditorState => Object.freeze({ status: "closed", issued })

/** The last attempt handed out, which any new piece of work counts from. */
function issued(state: McpEditorState): number {
  return state.status === "closed" ? state.issued : state.attempt
}

function unchanged(state: McpEditorState, effects: readonly McpEditorEffect[] = NONE): McpEditorTransition {
  return { state, effects }
}

export function transitionMcpEditor(state: McpEditorState, event: McpEditorEvent): McpEditorTransition {
  if (event.type === "opened") {
    // Opening another server while a save is in flight would orphan it, as closing would.
    if (state.status === "saving") return unchanged(state)
    const attempt = issued(state) + 1

    if (event.target.kind === "new")
      return unchanged({
        status: "ready",
        attempt,
        target: event.target,
        basis: { tools: [], fingerprint: undefined },
        draft: blankDraft(event.target.scope),
        dirty: false,
        issues: [],
      })

    return {
      state: { status: "loading", attempt, target: event.target },
      effects: [{ type: "load", attempt, server: event.target.name }],
    }
  }

  if (event.type === "disposed") return unchanged(CLOSED(issued(state)))

  if (event.type === "close.requested") {
    // Refused while saving: the write is already on its way and would have no dialog to report to.
    if (state.status === "saving" || state.status === "closed") return unchanged(state)

    return { state: CLOSED(issued(state)), effects: [{ type: "close" }] }
  }

  if (event.type === "load.succeeded") {
    if (state.status !== "loading" || state.attempt !== event.attempt) return unchanged(state)

    return unchanged({
      status: "ready",
      attempt: state.attempt,
      target: state.target,
      basis: { tools: event.detail.tools, fingerprint: event.detail.fingerprint },
      draft: draftFromDetail(event.detail),
      dirty: false,
      issues: [],
    })
  }

  if (event.type === "load.failed") {
    if (state.status !== "loading" || state.attempt !== event.attempt) return unchanged(state)

    return unchanged({
      status: "failed",
      phase: "load",
      attempt: state.attempt,
      target: state.target,
      message: event.message,
    })
  }

  if (event.type === "retry.requested") {
    if (state.status !== "failed") return unchanged(state)

    if (state.target.kind === "edit")
      return {
        state: { status: "loading", attempt: issued(state) + 1, target: state.target },
        effects: [{ type: "load", attempt: issued(state) + 1, server: state.target.name }],
      }

    // A declaration that is not on disk yet has nothing to read back; the draft is the only copy.
    return unchanged({
      status: "ready",
      attempt: state.attempt,
      target: state.target,
      basis: state.phase === "save" ? state.basis : { tools: [], fingerprint: undefined },
      draft: state.phase === "save" ? state.draft : blankDraft(state.target.scope),
      dirty: state.phase === "save",
      issues: [],
    })
  }

  if (event.type === "draft.changed") {
    if (state.status === "ready")
      return unchanged({
        ...state,
        draft: event.draft,
        dirty: true,
        // Once the reader has seen what is wrong, the messages follow what they type.
        issues: state.issues.length === 0 ? state.issues : draftIssues(event.draft),
      })

    // Editing a save that failed returns to the form, so the message goes with the fix.
    if (state.status === "failed" && state.phase === "save")
      return unchanged({
        status: "ready",
        attempt: state.attempt,
        target: state.target,
        basis: state.basis,
        draft: event.draft,
        dirty: true,
        issues: [],
      })

    return unchanged(state)
  }

  if (event.type === "save.requested") {
    if (state.status === "ready" || (state.status === "failed" && state.phase === "save")) {
      // A conflicted basis would be refused again, so the dialog offers Reopen instead of Save.
      if (state.status === "failed" && state.conflict) return unchanged(state)

      const issues = draftIssues(state.draft)

      if (issues.length > 0)
        return unchanged({
          status: "ready",
          attempt: state.attempt,
          target: state.target,
          basis: state.basis,
          draft: state.draft,
          dirty: state.status === "ready" ? state.dirty : true,
          issues,
        })

      // A new attempt per save: a retry never adopts the answer of the save before it.
      const attempt = state.attempt + 1

      return {
        state: {
          status: "saving",
          attempt,
          target: state.target,
          basis: state.basis,
          draft: state.draft,
        },
        effects: [
          {
            type: "save",
            attempt,
            server: state.target.kind === "edit" ? state.target.name : state.draft.name.trim(),
            scope: state.draft.scope,
            fingerprint: state.basis.fingerprint,
            body: bodyFromDraft(state.draft),
          },
        ],
      }
    }

    return unchanged(state)
  }

  if (event.type === "save.succeeded") {
    if (state.status !== "saving" || state.attempt !== event.attempt) return unchanged(state)

    return {
      state: { status: "saved", attempt: state.attempt },
      effects: [{ type: "refresh" }, { type: "close" }],
    }
  }

  if (event.type === "save.failed") {
    if (state.status !== "saving" || state.attempt !== event.attempt) return unchanged(state)

    return unchanged({
      status: "failed",
      phase: "save",
      attempt: state.attempt,
      target: state.target,
      basis: state.basis,
      draft: state.draft,
      message: event.message,
      conflict: event.conflict,
    })
  }

  return unchanged(state)
}

/** The panel the dialog shows. Every other read below derives from this one variant. */
export function selectMcpEditorPhase(state: McpEditorState): McpEditorState["status"] {
  return state.status
}

export function selectMcpEditorSaving(state: McpEditorState): boolean {
  return state.status === "saving"
}

export function selectMcpEditorDraft(state: McpEditorState): McpEditorDraft | undefined {
  if (state.status === "ready" || state.status === "saving") return state.draft
  if (state.status === "failed" && state.phase === "save") return state.draft

  return undefined
}

export function selectMcpEditorTools(state: McpEditorState): readonly McpToolInfo[] {
  if (state.status === "ready" || state.status === "saving") return state.basis.tools
  if (state.status === "failed" && state.phase === "save") return state.basis.tools

  return []
}

export function selectMcpEditorIssues(state: McpEditorState): readonly McpEditorIssue[] {
  return state.status === "ready" ? state.issues : []
}

export function selectMcpEditorMessage(state: McpEditorState): string | undefined {
  return state.status === "failed" ? state.message : undefined
}

export function selectMcpEditorConflict(state: McpEditorState): boolean {
  return state.status === "failed" && state.phase === "save" && state.conflict
}

/**
 * Whether the footer offers Save. An untouched declaration has nothing to write back, and a
 * conflicted basis would only be refused again.
 */
export function selectMcpEditorCanSave(state: McpEditorState): boolean {
  if (state.status === "ready") return state.target.kind === "new" || state.dirty
  if (state.status === "failed" && state.phase === "save") return !state.conflict

  return false
}

/** Whether Escape, the close button and Cancel may close the dialog. */
export function selectMcpEditorCanClose(state: McpEditorState): boolean {
  return state.status !== "saving" && state.status !== "closed"
}
