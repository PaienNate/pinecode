import { describe, expect, test } from "vitest"
import { type SessionMessageAssistant } from "@opencode/client/promise"
import {
  advanceLiveRate,
  computeLiveTokensPerSecond,
  createLiveRateState,
  deriveLiveActivity,
  estimateAssistantStreamTokens,
  estimateTextTokens,
  formatLiveElapsed,
} from "./live-activity"

function makeAssistant(overrides: Partial<SessionMessageAssistant> = {}): SessionMessageAssistant {
  return {
    id: "msg_1",
    type: "assistant",
    agent: "build",
    model: { id: "anthropic/claude-sonnet-4-6", providerID: "anthropic" },
    time: { created: 1_000 },
    content: [],
    ...overrides,
  }
}

describe("live-activity token estimation and sliding-window rate", () => {
  test("estimates ASCII/code and CJK tokens sensibly", () => {
    expect(estimateTextTokens("")).toBe(0)
    expect(estimateTextTokens("abcd".repeat(10))).toBeCloseTo(10, 1)
    expect(estimateTextTokens("你好世界你好")).toBeCloseTo(4, 1)
  })

  test("tracks sliding-window tokens/s and drops to 0 after 4s silence", () => {
    let state = createLiveRateState()
    state = advanceLiveRate(state, { stepID: "msg_1", tokens: 0, now: 1_000, stepCreatedAt: 1_000 })
    expect(computeLiveTokensPerSecond(state, 1_500)).toBeUndefined()

    // First burst: 20 tokens in 500ms -> ~40 tok/s
    state = advanceLiveRate(state, { stepID: "msg_1", tokens: 20, now: 1_500, stepCreatedAt: 1_000 })
    expect(computeLiveTokensPerSecond(state, 1_500, 1_000)).toBe(40)

    // Steady stream: +100 tokens over 2s -> 50 tok/s
    state = advanceLiveRate(state, { stepID: "msg_1", tokens: 70, now: 2_500, stepCreatedAt: 1_000 })
    state = advanceLiveRate(state, { stepID: "msg_1", tokens: 120, now: 3_500, stepCreatedAt: 1_000 })
    const rate = computeLiveTokensPerSecond(state, 3_500, 1_000)
    expect(rate).toBeGreaterThanOrEqual(45)
    expect(rate).toBeLessThanOrEqual(55)

    // No new tokens for 4s -> instantaneous rate immediately drops to 0
    const unchanged = advanceLiveRate(state, { stepID: "msg_1", tokens: 120, now: 7_500, stepCreatedAt: 1_000 })
    expect(unchanged).toBe(state)
    expect(computeLiveTokensPerSecond(unchanged, 7_500, 1_000)).toBe(0)

    // New step resets cleanly
    const next = advanceLiveRate(unchanged, { stepID: "msg_2", tokens: 0, now: 8_000, stepCreatedAt: 8_000 })
    expect(next.stepID).toBe("msg_2")
    expect(next.lastTokens).toBe(0)
    expect(next.lastDeltaAt).toBe(8_000)
  })

  test("formats elapsed durations cleanly", () => {
    expect(formatLiveElapsed(0)).toBe("0s")
    expect(formatLiveElapsed(9)).toBe("9s")
    expect(formatLiveElapsed(60)).toBe("1m")
    expect(formatLiveElapsed(74)).toBe("1m 14s")
  })
})

describe("deriveLiveActivity phase and stall detection", () => {
  test("reports waitingFirstToken before firstToken arrives", () => {
    const assistant = makeAssistant({ time: { created: 1_000 }, content: [] })
    const rate = advanceLiveRate(createLiveRateState(), { stepID: "msg_1", tokens: 0, now: 1_000, stepCreatedAt: 1_000 })
    const act = deriveLiveActivity({ assistant, rateState: rate, now: 6_000 })

    expect(act.phase).toBe("waitingFirstToken")
    expect(act.elapsedSeconds).toBe(5)
    expect(act.tokensPerSecond).toBeUndefined()
    expect(act.stalled).toBe(false)
  })

  test("reports thinking and responding with live token rate", () => {
    const thinking = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [{ type: "reasoning", text: "Let me trace this carefully...".repeat(8), time: { created: 2_000 } }],
    })
    const tokens = estimateAssistantStreamTokens(thinking)
    let rate = advanceLiveRate(createLiveRateState(), { stepID: "msg_1", tokens: 0, now: 2_000, stepCreatedAt: 1_000 })
    rate = advanceLiveRate(rate, { stepID: "msg_1", tokens, now: 3_000, stepCreatedAt: 1_000 })

    const thinkAct = deriveLiveActivity({ assistant: thinking, rateState: rate, now: 3_000 })
    expect(thinkAct.phase).toBe("thinking")
    expect(thinkAct.tokensPerSecond).toBeGreaterThan(0)
    expect(thinkAct.stalled).toBe(false)

    const responding = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [{ type: "text", text: "Here is the fix...".repeat(10) }],
    })
    const respAct = deriveLiveActivity({ assistant: responding, rateState: rate, now: 3_200 })
    expect(respAct.phase).toBe("responding")
    expect(respAct.tokensPerSecond).toBeGreaterThan(0)
  })

  test("reports streamingTool with tool name and rate while generating edit args", () => {
    const assistant = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [
        {
          type: "tool",
          id: "call_1",
          name: "edit",
          time: { created: 2_000 },
          state: { status: "streaming", input: '{"path":"a.go","oldString":"foo","newString":"bar"}'.repeat(4) },
        },
      ],
    })
    const tokens = estimateAssistantStreamTokens(assistant)
    let rate = advanceLiveRate(createLiveRateState(), { stepID: "msg_1", tokens: 0, now: 2_000, stepCreatedAt: 1_000 })
    rate = advanceLiveRate(rate, { stepID: "msg_1", tokens, now: 3_000, stepCreatedAt: 1_000 })

    const act = deriveLiveActivity({ assistant, rateState: rate, now: 3_000 })
    expect(act.phase).toBe("streamingTool")
    expect(act.toolName).toBe("edit")
    expect(act.tokensPerSecond).toBeGreaterThan(0)
  })

  test("never marks running shell/tool or user waits as stalled even after 30s", () => {
    const runningShell = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [
        {
          type: "tool",
          id: "call_sh",
          name: "shell",
          time: { created: 2_000, ran: 3_000 },
          state: { status: "running", input: { command: "go test ./..." }, metadata: {} },
        },
      ],
    })
    const rate = advanceLiveRate(createLiveRateState(), { stepID: "msg_1", tokens: 10, now: 2_500, stepCreatedAt: 1_000 })

    const shellAct = deriveLiveActivity({ assistant: runningShell, rateState: rate, now: 33_000 })
    expect(shellAct.phase).toBe("waitingShell")
    expect(shellAct.elapsedSeconds).toBe(30)
    expect(shellAct.stalled).toBe(false)

    const approvalAct = deriveLiveActivity({ blocked: "approval", assistant: runningShell, rateState: rate, now: 33_000 })
    expect(approvalAct.phase).toBe("waitingApproval")
    expect(approvalAct.stalled).toBe(false)
  })

  test("flags prolonged upstream silence as stalled and avoids false stall right after tool completion", () => {
    const streaming = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [{ type: "text", text: "partial output" }],
    })
    const rate = advanceLiveRate(createLiveRateState(), { stepID: "msg_1", tokens: 4, now: 3_000, stepCreatedAt: 1_000 })

    // 16s without any new delta while streaming -> stalled!
    const stalled = deriveLiveActivity({ assistant: streaming, rateState: rate, now: 19_000 })
    expect(stalled.phase).toBe("stalled")
    expect(stalled.stalled).toBe(true)
    expect(stalled.silentSeconds).toBe(16)

    // Regression: a 25s shell command just completed at t=28s; at t=29s we are waiting
    // 1s for the next step, NOT stalled for 26s!
    const afterTool = makeAssistant({
      time: { created: 1_000, firstToken: 2_000, streamed: 3_000, completed: 28_000 },
      content: [
        {
          type: "tool",
          id: "call_sh",
          name: "shell",
          time: { created: 2_000, ran: 3_000, completed: 28_000 },
          state: { status: "completed", input: {}, content: [] },
        },
      ],
    })
    const postTool = deriveLiveActivity({ assistant: afterTool, rateState: rate, now: 29_000 })
    expect(postTool.phase).toBe("waitingFirstToken")
    expect(postTool.stalled).toBe(false)
    expect(postTool.elapsedSeconds).toBe(1)
  })

  test("resets silence timer after answering a delayed question or permission", () => {
    const asst = makeAssistant({
      time: { created: 1_000, firstToken: 2_000 },
      content: [
        { type: "reasoning", text: "Need user confirmation", time: { created: 2_000, completed: 4_000 } },
      ],
    })
    const rate = { ...createLiveRateState(), stepID: "msg_asst_1", startedAt: 1_000, lastDeltaAt: 4_000 }

    // While blocked for 5 minutes waiting on the user, never stalled.
    const blocked = deriveLiveActivity({
      blocked: "answer",
      assistant: asst,
      rateState: rate,
      now: 304_000,
    })
    expect(blocked.phase).toBe("waitingAnswer")
    expect(blocked.stalled).toBe(false)
    expect(blocked.silentSeconds).toBe(0)

    // Immediately after answering at t=304_000, silence starts from 0 instead of 300s.
    const rightAfter = deriveLiveActivity({
      unblockedAt: 304_000,
      assistant: asst,
      rateState: rate,
      now: 306_000,
    })
    expect(rightAfter.stalled).toBe(false)
    expect(rightAfter.silentSeconds).toBe(2)

    // Only stalls if 15s of genuine upstream silence elapse after answering.
    const trulyStalled = deriveLiveActivity({
      unblockedAt: 304_000,
      assistant: asst,
      rateState: rate,
      now: 320_000,
    })
    expect(trulyStalled.phase).toBe("stalled")
    expect(trulyStalled.stalled).toBe(true)
    expect(trulyStalled.silentSeconds).toBe(16)
  })
})
