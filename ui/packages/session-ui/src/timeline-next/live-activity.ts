import { type SessionMessageAssistant, type SessionMessageAssistantTool } from "@opencode/client/promise"
import { collapseExecuteCalls } from "./codemode"
import { toolRule } from "./rules"

export type LiveActivityPhase =
  | "waitingApproval"
  | "waitingAnswer"
  | "waitingShell"
  | "retrying"
  | "runningTool"
  | "streamingTool"
  | "thinking"
  | "responding"
  | "waitingFirstToken"
  | "stalled"
  | "working"

export interface LiveActivity {
  readonly phase: LiveActivityPhase
  readonly toolName?: string
  readonly retryAttempt?: number
  readonly elapsedSeconds: number
  readonly silentSeconds: number
  readonly tokensPerSecond?: number
  readonly stalled: boolean
}

export interface LiveRateSample {
  readonly at: number
  readonly tokens: number
}

export interface LiveRateState {
  readonly stepID: string | undefined
  readonly startedAt: number
  readonly lastDeltaAt: number
  readonly lastTokens: number
  readonly samples: readonly LiveRateSample[]
}

export const LIVE_RATE_WINDOW_MS = 4_000
export const LIVE_RATE_SILENT_ZERO_MS = 4_000
export const LIVE_STALL_THRESHOLD_SECONDS = 15
const LIVE_RATE_COALESCE_MS = 150

export function createLiveRateState(): LiveRateState {
  return {
    stepID: undefined,
    startedAt: 0,
    lastDeltaAt: 0,
    lastTokens: 0,
    samples: [],
  }
}

/**
 * Lightweight, allocation-free token estimator for live streaming throughput:
 * ~1.5 chars/token for CJK/full-width runes, ~4 chars/token for ASCII/Latin/code.
 */
export function estimateTextTokens(text: string): number {
  if (!text) return 0
  let cjk = 0
  let other = 0
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i)
    if (
      (code >= 0x2e80 && code <= 0x9fff) ||
      (code >= 0xac00 && code <= 0xd7af) ||
      (code >= 0xf900 && code <= 0xfaff) ||
      (code >= 0xff00 && code <= 0xffef)
    ) {
      cjk++
    } else {
      other++
    }
  }
  return cjk / 1.5 + other / 4
}

/**
 * Estimates total streamed output tokens currently present on an assistant step
 * (text, reasoning, and streaming tool JSON input).
 */
export function estimateAssistantStreamTokens(assistant: SessionMessageAssistant | undefined): number {
  if (!assistant) return 0
  let total = 0
  for (const part of assistant.content) {
    if (part.type === "text" || part.type === "reasoning") {
      total += estimateTextTokens(part.text)
    } else if (part.type === "tool" && part.state.status === "streaming") {
      total += estimateTextTokens(part.state.input)
    }
  }
  return total
}

/**
 * Pure sliding-window state transition for live token throughput and silence tracking.
 * Returns the previous state object unchanged when nothing meaningful updated.
 */
export function advanceLiveRate(
  state: LiveRateState,
  input: {
    readonly stepID: string | undefined
    readonly tokens: number
    readonly now: number
    readonly stepCreatedAt?: number
    readonly windowMs?: number
  },
): LiveRateState {
  const windowMs = input.windowMs ?? LIVE_RATE_WINDOW_MS
  const tokens = Math.max(0, input.tokens)

  if (input.stepID !== state.stepID) {
    const startedAt = input.stepCreatedAt ?? input.now
    return {
      stepID: input.stepID,
      startedAt,
      lastDeltaAt: input.now,
      lastTokens: tokens,
      samples: [{ at: input.now, tokens }],
    }
  }

  // No new tokens arrived since the last check; preserve lastDeltaAt so silence
  // duration and stall detection remain accurate.
  if (tokens <= state.lastTokens + 0.01) {
    return state
  }

  const cutoff = input.now - windowMs
  let keepFrom = 0
  while (keepFrom < state.samples.length - 1 && state.samples[keepFrom + 1].at <= cutoff) {
    keepFrom++
  }

  const nextSamples = state.samples.slice(keepFrom)
  const tail = nextSamples.at(-1)
  if (tail && input.now - tail.at < LIVE_RATE_COALESCE_MS) {
    nextSamples[nextSamples.length - 1] = { at: input.now, tokens }
  } else {
    nextSamples.push({ at: input.now, tokens })
  }

  return {
    stepID: state.stepID,
    startedAt: state.startedAt,
    lastDeltaAt: input.now,
    lastTokens: tokens,
    samples: nextSamples,
  }
}

/**
 * Computes instantaneous output tokens/second over the recent sliding window.
 * Drops to 0 once no new tokens arrive for LIVE_RATE_SILENT_ZERO_MS so stalls
 * are immediately visible.
 */
export function computeLiveTokensPerSecond(
  state: LiveRateState,
  now: number,
  firstTokenAt?: number,
): number | undefined {
  if (state.lastTokens < 1) return undefined

  const silentMs = Math.max(0, now - state.lastDeltaAt)
  if (silentMs >= LIVE_RATE_SILENT_ZERO_MS) return 0

  const anchor = state.samples[0]
  if (!anchor) return undefined

  const spanMs = now - anchor.at
  if (spanMs >= 500 && state.samples.length >= 2) {
    const delta = Math.max(0, state.lastTokens - anchor.tokens)
    return Math.max(0, Math.round(delta / (spanMs / 1_000)))
  }

  // Right after the first burst (<500ms of samples), fall back to cumulative rate
  // from firstToken so the indicator responds smoothly instead of flashing 0.
  const origin = firstTokenAt ?? state.startedAt
  const totalSec = Math.max(0.25, (now - origin) / 1_000)
  return Math.max(0, Math.round(state.lastTokens / totalSec))
}

function isRunningShell(tool: SessionMessageAssistantTool) {
  if (toolRule(tool).name === "shell") return true
  if (tool.name !== "execute" || tool.state.status !== "running") return false
  return collapseExecuteCalls(tool).some((call) => call.tool === "shell" && call.status === "running")
}

/**
 * Formats an elapsed duration in seconds cleanly (`5s`, `1m 14s`).
 */
export function formatLiveElapsed(seconds: number): string {
  const clamped = Math.max(0, Math.floor(seconds))
  if (clamped < 60) return `${clamped}s`
  const mins = Math.floor(clamped / 60)
  const secs = clamped % 60
  return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
}

/**
 * Pure selector deriving the active turn's fine-grained phase, elapsed time,
 * instantaneous token rate, and silence/stall status.
 */
export function deriveLiveActivity(input: {
  readonly blocked?: "approval" | "answer"
  readonly unblockedAt?: number
  readonly assistant?: SessionMessageAssistant
  readonly turnStartedAt?: number
  readonly rateState: LiveRateState
  readonly now: number
  readonly stallThresholdSeconds?: number
}): LiveActivity {
  const { blocked, assistant, rateState, now } = input
  const stallThreshold = input.stallThresholdSeconds ?? LIVE_STALL_THRESHOLD_SECONDS
  const content = assistant?.content ?? []
  const baseStart = assistant?.time.created ?? input.turnStartedAt ?? now
  const elapsedSeconds = Math.max(0, Math.floor((now - baseStart) / 1_000))
  let lastActivityAt = Math.max(baseStart, rateState.lastDeltaAt)
  if (input.unblockedAt !== undefined) {
    lastActivityAt = Math.max(lastActivityAt, input.unblockedAt)
  }
  if (assistant?.time.firstToken !== undefined) {
    lastActivityAt = Math.max(lastActivityAt, assistant.time.firstToken)
  }
  if (assistant?.time.streamed !== undefined) {
    lastActivityAt = Math.max(lastActivityAt, assistant.time.streamed)
  }
  if (assistant?.time.completed !== undefined) {
    lastActivityAt = Math.max(lastActivityAt, assistant.time.completed)
  }
  for (const part of content) {
    if (part.type === "reasoning" && part.time?.completed !== undefined) {
      lastActivityAt = Math.max(lastActivityAt, part.time.completed)
    } else if (part.type === "tool") {
      if (part.time.completed !== undefined) {
        lastActivityAt = Math.max(lastActivityAt, part.time.completed)
      } else if (part.time.ran !== undefined) {
        lastActivityAt = Math.max(lastActivityAt, part.time.ran)
      }
    }
  }
  const silentSeconds = Math.max(0, Math.floor((now - lastActivityAt) / 1_000))

  if (blocked === "approval") {
    return { phase: "waitingApproval", elapsedSeconds, silentSeconds: 0, stalled: false }
  }
  if (blocked === "answer") {
    return { phase: "waitingAnswer", elapsedSeconds, silentSeconds: 0, stalled: false }
  }
  if (assistant?.retry) {
    return {
      phase: "retrying",
      retryAttempt: assistant.retry.attempt,
      elapsedSeconds,
      silentSeconds: 0,
      stalled: false,
    }
  }

  // Running tool calls wait on local execution (shell, subagent, grep, etc.), not
  // upstream token streaming, so never flag them as upstream-stalled.
  const runningTool = content.findLast(
    (part): part is SessionMessageAssistantTool => part.type === "tool" && part.state.status === "running",
  )
  if (runningTool) {
    const toolElapsed = Math.max(0, Math.floor((now - (runningTool.time.ran ?? runningTool.time.created)) / 1_000))
    if (isRunningShell(runningTool)) {
      return {
        phase: "waitingShell",
        toolName: runningTool.name,
        elapsedSeconds: toolElapsed,
        silentSeconds: 0,
        stalled: false,
      }
    }
    return {
      phase: "runningTool",
      toolName: runningTool.name,
      elapsedSeconds: toolElapsed,
      silentSeconds: 0,
      stalled: false,
    }
  }

  // Streaming or waiting for upstream response: flag prolonged silence as stalled.
  if (silentSeconds >= stallThreshold) {
    return {
      phase: "stalled",
      elapsedSeconds,
      silentSeconds,
      stalled: true,
    }
  }

  const rate = computeLiveTokensPerSecond(rateState, now, assistant?.time.firstToken)

  const streamingTool = content.findLast(
    (part): part is SessionMessageAssistantTool => part.type === "tool" && part.state.status === "streaming",
  )
  if (streamingTool) {
    return {
      phase: "streamingTool",
      toolName: streamingTool.name,
      elapsedSeconds,
      silentSeconds,
      tokensPerSecond: rate,
      stalled: false,
    }
  }

  if (!assistant || (assistant.time.firstToken === undefined && content.length === 0)) {
    return {
      phase: "waitingFirstToken",
      elapsedSeconds,
      silentSeconds,
      stalled: false,
    }
  }

  const last = content.at(-1)
  if (last?.type === "reasoning" && last.time?.completed === undefined) {
    return {
      phase: "thinking",
      elapsedSeconds,
      silentSeconds,
      tokensPerSecond: rate,
      stalled: false,
    }
  }

  if (last?.type === "text" && assistant.time.streamed === undefined) {
    return {
      phase: "responding",
      elapsedSeconds,
      silentSeconds,
      tokensPerSecond: rate,
      stalled: false,
    }
  }

  // Previous assistant step completed (e.g. tool finished) and next model step is
  // starting up: show waitingFirstToken elapsed since the previous step ended.
  if (assistant.time.completed !== undefined) {
    const waitElapsed = Math.max(0, Math.floor((now - assistant.time.completed) / 1_000))
    return {
      phase: "waitingFirstToken",
      elapsedSeconds: waitElapsed,
      silentSeconds,
      stalled: false,
    }
  }

  return {
    phase: "working",
    elapsedSeconds,
    silentSeconds,
    tokensPerSecond: rate,
    stalled: false,
  }
}
