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

/* oxlint-disable anti-slop/require-safety-comment-for-type-assertion -- the machine passes the forked session through untouched */
const forked = { id: "ses_1", location: { directory: "C:/repo" } } as SessionInfo

const draft: SessionTreeDraft = { prompt: [{ type: "text", content: "retry this", start: 0, end: 10 }], context: [] }

const request = (messageID = "msg_1"): SessionTreeEvent => ({
  type: "fork.requested",
  sessionID: "ses_1",
  boundary: { type: "before", messageID, draft },
})

function replay(events: SessionTreeEvent[], from: SessionTreeState) {
  return events.reduce<SessionTreeTransition[]>((steps, event) => {
    steps.push(transitionSessionTree(steps.at(-1)?.state ?? from, event))

    return steps
  }, [])
}

function forking(surface: SessionTreeSurface) {
  return transitionSessionTree(createSessionTreeState(surface), request()).state
}

describe("transitionSessionTree", () => {
  test("a second Enter or row click while a fork runs sends nothing", () => {
    const [first, second, other] = replay([request(), request(), request("msg_2")], createSessionTreeState("dialog"))

    expect(first?.effects).toEqual([
      { type: "fork.start", attempt: 1, sessionID: "ses_1", target: { type: "before", messageID: "msg_1" }, timeoutMs: TREE_TIMEOUT_MS },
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

  test("dismissing the dialog mid-fork cancels it, and its late result neither navigates nor toasts", () => {
    const [closed, succeeded, failed] = replay(
      [
        { type: "disposed" },
        { type: "fork.succeeded", attempt: 1, session: forked },
        { type: "fork.failed", attempt: 1, message: "boom" },
      ],
      forking("dialog"),
    )

    expect(closed?.state).toEqual({ status: "closed", surface: "dialog", attempt: 1 })
    expect(closed?.effects).toEqual([{ type: "fork.cancel", attempt: 1 }])
    expect(succeeded?.state).toBe(closed!.state)
    expect(succeeded?.effects).toEqual([])
    expect(failed?.state).toBe(closed!.state)
    expect(failed?.effects).toEqual([])
  })

  test("the dialog opens its fork, closes once, and stays disabled through its exit animation", () => {
    const [opened, disposed] = replay(
      [{ type: "fork.succeeded", attempt: 1, session: forked }, { type: "disposed" }],
      forking("dialog"),
    )

    expect(opened?.effects).toEqual([
      { type: "fork.open", attempt: 1, session: forked, draft },
      { type: "dialog.close" },
    ])
    expect(selectSessionTreeView(opened!.state)).toEqual({ disabled: true, pending: undefined })
    expect(disposed?.state).toBe(opened!.state)
    expect(disposed?.effects).toEqual([])
  })

  test("selecting another leaf switches the existing session without recalling a prompt", () => {
    const [started, opened] = replay(
      [
        { type: "fork.requested", sessionID: "ses_1", boundary: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" } },
        { type: "fork.succeeded", attempt: 1, session: forked },
      ],
      createSessionTreeState("dialog"),
    )

    expect(started?.effects).toEqual([
      { type: "fork.start", attempt: 1, sessionID: "ses_1", target: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" }, timeoutMs: TREE_TIMEOUT_MS },
    ])
    expect(selectSessionTreeView(started!.state)).toEqual({ disabled: true, pending: { type: "node", entryID: "ent_c", expectedLeaf: "ent_d" } })
    expect(opened?.effects).toEqual([
      { type: "fork.open", attempt: 1, session: forked, draft: undefined },
      { type: "dialog.close" },
    ])
  })

  test("the timeline opens its fork without a dialog and can fork again", () => {
    const [opened, again] = replay(
      [{ type: "fork.succeeded", attempt: 1, session: forked }, request("msg_2")],
      forking("inline"),
    )

    expect(opened?.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(opened?.effects).toEqual([{ type: "fork.open", attempt: 1, session: forked, draft }])
    expect(again?.effects).toEqual([
      { type: "fork.start", attempt: 2, sessionID: "ses_1", target: { type: "before", messageID: "msg_2" }, timeoutMs: TREE_TIMEOUT_MS },
    ])
  })

  test("a failed fork toasts and lets the user pick again", () => {
    const [failed, retried] = replay(
      [{ type: "fork.failed", attempt: 1, message: "500" }, request()],
      forking("dialog"),
    )

    expect(failed?.state).toEqual({ status: "idle", surface: "dialog", attempt: 1 })
    expect(failed?.effects).toEqual([{ type: "fork.fail", attempt: 1, message: "500" }])
    expect(selectSessionTreeView(failed!.state).disabled).toBe(false)
    expect(retried?.state).toMatchObject({ status: "forking", attempt: 2 })
  })

  test("a hung fork times out, and a result from the timed-out request is dropped", () => {
    const [timedOut, retried, late, current] = replay(
      [
        { type: "fork.timed-out", attempt: 1 },
        request(),
        { type: "fork.succeeded", attempt: 1, session: forked },
        { type: "fork.succeeded", attempt: 2, session: forked },
      ],
      forking("inline"),
    )

    expect(timedOut?.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(timedOut?.effects).toEqual([
      { type: "fork.cancel", attempt: 1 },
      { type: "fork.fail", attempt: 1 },
    ])
    expect(late?.state).toBe(retried!.state)
    expect(late?.effects).toEqual([])
    expect(current?.effects).toEqual([{ type: "fork.open", attempt: 2, session: forked, draft }])
  })

  test("another session closes the picker, cancelling its fork", () => {
    const idle = createSessionTreeState("dialog")
    const fromIdle = transitionSessionTree(idle, { type: "session.changed" })
    const fromForking = transitionSessionTree(forking("dialog"), { type: "session.changed" })

    expect(fromIdle.state).toEqual({ status: "closed", surface: "dialog", attempt: 0 })
    expect(fromIdle.effects).toEqual([{ type: "dialog.close" }])
    expect(fromForking.effects).toEqual([{ type: "fork.cancel", attempt: 1 }, { type: "dialog.close" }])
  })

  test("another session cancels a timeline fork, and the fork's own navigation does not", () => {
    const cancelled = transitionSessionTree(forking("inline"), { type: "session.changed" })
    const opened = transitionSessionTree(forking("inline"), { type: "fork.succeeded", attempt: 1, session: forked })
    const navigated = transitionSessionTree(opened.state, { type: "session.changed" })

    expect(cancelled.state).toEqual({ status: "idle", surface: "inline", attempt: 1 })
    expect(cancelled.effects).toEqual([{ type: "fork.cancel", attempt: 1 }])
    expect(navigated.state).toBe(opened.state)
    expect(navigated.effects).toEqual([])
  })
})
