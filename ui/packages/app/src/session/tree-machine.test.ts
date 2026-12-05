import { describe, expect, test } from "bun:test"
import type { SessionInfo } from "@opencode/client/promise"
import {
  createSessionTreeState,
  TREE_TIMEOUT_MS,
  selectSessionTreeView,
  transitionSessionTree,
  type SessionTreeDraft,
  type SessionTreeEvent,
  type SessionTreeState,
  type SessionTreeSurface,
  type SessionTreeTransition,
} from "./tree-machine"

/* oxlint-disable anti-slop/require-safety-comment-for-type-assertion -- the machine passes the existing session through untouched */
const session = { id: "ses_1", location: { directory: "C:/repo" } } as SessionInfo

const draft: SessionTreeDraft = { prompt: [{ type: "text", content: "retry this", start: 0, end: 10 }], context: [] }

const request = (messageID = "msg_1"): SessionTreeEvent => ({
  type: "selection.requested",
  sessionID: "ses_1",
  boundary: { type: "before", messageID, draft },
})

function replay(events: SessionTreeEvent[], from: SessionTreeState) {
  return events.reduce<SessionTreeTransition[]>((steps, event) => {
    steps.push(transitionSessionTree(steps.at(-1)?.state ?? from, event))

    return steps
  }, [])
}

function selecting(surface: SessionTreeSurface) {
  return transitionSessionTree(createSessionTreeState(surface), request()).state
}

describe("transitionSessionTree", () => {
  test("a second Enter or row click while a selection runs sends nothing", () => {
    const [first, second, other] = replay([request(), request(), request("msg_2")], createSessionTreeState("dialog"))

    expect(first?.effects).toEqual([
      { type: "selection.start", attempt: 1, sessionID: "ses_1", target: { type: "before", messageID: "msg_1" }, timeoutMs: TREE_TIMEOUT_MS },
    ])
    expect(second?.state).toBe(first!.state)
    expect(second?.effects).toEqual([])
    expect(other?.state).toBe(first!.state)
    expect(other?.effects).toEqual([])
    expect(selectSessionTreeView(first!.state)).toEqual({
      disabled: true,
      pending: { type: "before", messageID: "msg_1" },
    })
  })

  test("dismissing the dialog during selection cancels it, and its late result neither restores a draft nor toasts", () => {
    const [closed, succeeded, failed] = replay(
      [
        { type: "disposed" },
        { type: "selection.succeeded", attempt: 1, session: session },
        { type: "selection.failed", attempt: 1, message: "boom" },
      ],
      selecting("dialog"),
    )

    expect(closed?.state).toEqual({ status: "closed", surface: "dialog", attempt: 1 })
    expect(closed?.effects).toEqual([{ type: "selection.cancel", attempt: 1 }])
    expect(succeeded?.state).toBe(closed!.state)
    expect(succeeded?.effects).toEqual([])
    expect(failed?.state).toBe(closed!.state)
    expect(failed?.effects).toEqual([])
  })

  test("the dialog applies the selection, closes once, and stays disabled through its exit animation", () => {
    const [opened, disposed] = replay(
      [{ type: "selection.succeeded", attempt: 1, session: session }, { type: "disposed" }],
      selecting("dialog"),
    )

    expect(opened?.effects).toEqual([
      { type: "selection.apply", attempt: 1, session: session, draft },
      { type: "dialog.close" },
    ])
    expect(selectSessionTreeView(opened!.state)).toEqual({ disabled: true, pending: undefined })
    expect(disposed?.state).toBe(opened!.state)
    expect(disposed?.effects).toEqual([])
  })

  test("selecting another leaf switches the existing session without recalling a prompt", () => {
    const [started, opened] = replay(
      [
        { type: "selection.requested", sessionID: "ses_1", boundary: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" } },
        { type: "selection.succeeded", attempt: 1, session: session },
      ],
      createSessionTreeState("dialog"),
    )

    expect(started?.effects).toEqual([
      { type: "selection.start", attempt: 1, sessionID: "ses_1", target: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" }, timeoutMs: TREE_TIMEOUT_MS },
    ])
    expect(selectSessionTreeView(started!.state)).toEqual({ disabled: true, pending: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" } })
    expect(opened?.effects).toEqual([
      { type: "selection.apply", attempt: 1, session: session, draft: undefined },
      { type: "dialog.close" },
    ])
  })

  test("the timeline applies the selection without a dialog and can select again", () => {
    const [opened, again] = replay(
      [{ type: "selection.succeeded", attempt: 1, session: session }, request("msg_2")],
      selecting("inline"),
    )

    expect(opened?.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(opened?.effects).toEqual([{ type: "selection.apply", attempt: 1, session: session, draft }])
    expect(again?.effects).toEqual([
      { type: "selection.start", attempt: 2, sessionID: "ses_1", target: { type: "before", messageID: "msg_2" }, timeoutMs: TREE_TIMEOUT_MS },
    ])
  })

  test("a failed selection toasts and lets the user pick again", () => {
    const [failed, retried] = replay(
      [{ type: "selection.failed", attempt: 1, message: "500" }, request()],
      selecting("dialog"),
    )

    expect(failed?.state).toEqual({ status: "idle", surface: "dialog", attempt: 1 })
    expect(failed?.effects).toEqual([{ type: "selection.fail", attempt: 1, message: "500" }])
    expect(selectSessionTreeView(failed!.state).disabled).toBe(false)
    expect(retried?.state).toMatchObject({ status: "selecting", attempt: 2 })
  })

  test("a hung selection times out, and a result from the timed-out request is dropped", () => {
    const [timedOut, retried, late, current] = replay(
      [
        { type: "selection.timed-out", attempt: 1 },
        request(),
        { type: "selection.succeeded", attempt: 1, session: session },
        { type: "selection.succeeded", attempt: 2, session: session },
      ],
      selecting("inline"),
    )

    expect(timedOut?.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(timedOut?.effects).toEqual([
      { type: "selection.cancel", attempt: 1 },
      { type: "selection.fail", attempt: 1 },
    ])
    expect(late?.state).toBe(retried!.state)
    expect(late?.effects).toEqual([])
    expect(current?.effects).toEqual([{ type: "selection.apply", attempt: 2, session: session, draft }])
  })

  test("another session closes the picker, cancelling its selection", () => {
    const idle = createSessionTreeState("dialog")
    const fromIdle = transitionSessionTree(idle, { type: "session.changed" })
    const fromSelecting = transitionSessionTree(selecting("dialog"), { type: "session.changed" })

    expect(fromIdle.state).toEqual({ status: "closed", surface: "dialog", attempt: 0 })
    expect(fromIdle.effects).toEqual([{ type: "dialog.close" }])
    expect(fromSelecting.effects).toEqual([{ type: "selection.cancel", attempt: 1 }, { type: "dialog.close" }])
  })

  test("another session cancels a pending timeline selection and has no effect after it settles", () => {
    const cancelled = transitionSessionTree(selecting("inline"), { type: "session.changed" })
    const opened = transitionSessionTree(selecting("inline"), { type: "selection.succeeded", attempt: 1, session: session })
    const navigated = transitionSessionTree(opened.state, { type: "session.changed" })

    expect(cancelled.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(cancelled.effects).toEqual([{ type: "selection.cancel", attempt: 1 }])
    expect(navigated.state).toBe(opened.state)
    expect(navigated.effects).toEqual([])
  })
})
