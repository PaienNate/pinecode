/** The New timeline, as the app sees it: its rows, how they draw, and the status line below a working turn. */
export { createNextTimelineProjection } from "./projection"

export { createNextTimelineRowRenderer } from "./row"

export { laneGap } from "./spacing"

export { timelineStatus } from "./status"

export {
  advanceLiveRate,
  computeLiveTokensPerSecond,
  createLiveRateState,
  deriveLiveActivity,
  estimateAssistantStreamTokens,
  estimateTextTokens,
  formatLiveElapsed,
  LIVE_RATE_SILENT_ZERO_MS,
  LIVE_RATE_WINDOW_MS,
  LIVE_STALL_THRESHOLD_SECONDS,
  type LiveActivity,
  type LiveActivityPhase,
  type LiveRateSample,
  type LiveRateState,
} from "./live-activity"

export { StatusLane } from "./status-line"
