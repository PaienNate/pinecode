import { type ECharts, type EChartsCoreOption, type graphic, type init } from "echarts/core"

export type { ECharts, EChartsCoreOption }

export interface EChartsRuntime {
  init: typeof init
  graphic: typeof graphic
}

let cached: Promise<EChartsRuntime> | undefined

/**
 * Dynamically imports the dedicated tree-shaken ECharts runtime module so
 * unused charts/components (Geo, Map, Pie, SVG renderer, etc.) are eliminated
 * and the main bundle pays zero ECharts overhead until the Server tab opens.
 */
export function loadECharts(): Promise<EChartsRuntime> {
  if (!cached) {
    cached = import("./echarts-runtime")
  }
  return cached
}
