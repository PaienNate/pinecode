import { graphic, init, use } from "echarts/core"
import { GaugeChart, LineChart } from "echarts/charts"
import { GridComponent, LegendComponent, TooltipComponent } from "echarts/components"
import { CanvasRenderer } from "echarts/renderers"

use([GaugeChart, LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])

export { init, graphic }
