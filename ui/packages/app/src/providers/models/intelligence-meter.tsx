import { createSignal, For, Show, type Component } from "solid-js"
import { Icon } from "@opencode/ui/icon"
import { useLanguage } from "@/runtime/i18n/language"

export type ModelBaseline = {
  key: string
  name: string
  score: number
}

const BASELINE_STORAGE_KEY = "pinecode.model.benchmark.baseline.v1"

function loadStoredBaseline(): ModelBaseline | undefined {
  if (typeof window === "undefined") return undefined
  try {
    const raw = window.localStorage.getItem(BASELINE_STORAGE_KEY)
    if (!raw) return undefined
    const parsed = JSON.parse(raw) as Partial<ModelBaseline>
    if (
      typeof parsed.key === "string" &&
      parsed.key &&
      typeof parsed.name === "string" &&
      typeof parsed.score === "number" &&
      Number.isFinite(parsed.score) &&
      parsed.score > 0
    ) {
      return { key: parsed.key, name: parsed.name, score: parsed.score }
    }
  } catch {
    // Ignore invalid localStorage payload.
  }
  return undefined
}

const [baselineSignal, setBaselineSignal] = createSignal<ModelBaseline | undefined>(loadStoredBaseline())

export function useModelBaseline() {
  const set = (next: ModelBaseline | undefined) => {
    setBaselineSignal(next)
    if (typeof window === "undefined") return
    try {
      if (!next) {
        window.localStorage.removeItem(BASELINE_STORAGE_KEY)
      } else {
        window.localStorage.setItem(BASELINE_STORAGE_KEY, JSON.stringify(next))
      }
    } catch {
      // Ignore storage quota errors.
    }
  }

  const toggle = (candidate: ModelBaseline) => {
    const current = baselineSignal()
    if (current && normalizeMatchName(current.name) === normalizeMatchName(candidate.name)) {
      set(undefined)
      return
    }
    set(candidate)
  }

  const clear = () => set(undefined)

  const isBaseline = (key: string, name?: string) => {
    const current = baselineSignal()
    if (!current) return false
    if (current.key === key) return true
    if (name && normalizeMatchName(current.name) === normalizeMatchName(name)) return true
    return false
  }

  return {
    current: baselineSignal,
    set,
    toggle,
    clear,
    isBaseline,
  }
}

export function normalizeMatchName(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/^.*\//, "")
    .replace(/\([^)]*\)/g, "")
    .replace(/:(free|thinking|extended|exacto|nitro|floor|online)$/i, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
}

type BatteryTier = {
  bars: number
  /** Vibrant fill color for lit battery segments and terminal nub. */
  fillColor: string
  /** Border color of the battery shell. */
  borderColor: string
  /** Score text color (theme-aware CSS variable). */
  textColor: string
  /** Subtle tint inside the battery body so lit bars pop clearly. */
  shellBg: string
}

function batteryTierFor(score: number | undefined): BatteryTier {
  if (score === undefined || !Number.isFinite(score) || score <= 0) {
    return {
      bars: 0,
      fillColor: "var(--v2-border-border-base)",
      borderColor: "var(--v2-border-border-base)",
      textColor: "var(--v2-text-text-faint)",
      shellBg: "transparent",
    }
  }
  if (score >= 52) {
    return {
      bars: 4,
      fillColor: "#10b981",
      borderColor: "#10b981",
      textColor: "var(--v2-state-fg-success)",
      shellBg: "rgba(16, 185, 129, 0.12)",
    }
  }
  if (score >= 40) {
    return {
      bars: 3,
      fillColor: "#0ea5e9",
      borderColor: "#0ea5e9",
      textColor: "var(--v2-state-fg-info)",
      shellBg: "rgba(14, 165, 233, 0.12)",
    }
  }
  if (score >= 28) {
    return {
      bars: 2,
      fillColor: "#f59e0b",
      borderColor: "#f59e0b",
      textColor: "var(--v2-state-fg-warning)",
      shellBg: "rgba(245, 158, 11, 0.12)",
    }
  }
  return {
    bars: 1,
    fillColor: "#ef4444",
    borderColor: "#ef4444",
    textColor: "var(--v2-state-fg-danger)",
    shellBg: "rgba(239, 68, 68, 0.12)",
  }
}

const SEGMENTS = [1, 2, 3, 4] as const

export const IntelligenceMeter: Component<{
  score?: number
  modelKey: string
  modelName: string
  /** Clicking the meter toggles this model as the calibration baseline. */
  calibratable?: boolean
  /** Compact mode omits the extra text padding (used inside tight search-list rows). */
  compact?: boolean
}> = (props) => {
  const language = useLanguage()
  const baseline = useModelBaseline()

  const tier = () => batteryTierFor(props.score)
  const hasScore = () => props.score !== undefined && Number.isFinite(props.score) && props.score > 0
  const isBase = () => hasScore() && baseline.isBaseline(props.modelKey, props.modelName)
  const delta = () => {
    const base = baseline.current()
    if (!base || !hasScore() || isBase()) return undefined
    return (props.score ?? 0) - base.score
  }

  const tooltipText = () => {
    if (!hasScore()) return language.t("model.benchmark.unranked")
    const base = baseline.current()
    const scoreStr = props.score!.toFixed(1)
    const parts = [language.t("model.benchmark.tooltip", { score: scoreStr })]
    if (isBase()) {
      parts.push(language.t("model.baseline.currentHint"))
    } else if (base) {
      const d = (props.score ?? 0) - base.score
      const pct = base.score > 0 ? Math.round((d / base.score) * 100) : 0
      const signed = `${d >= 0 ? "+" : ""}${d.toFixed(1)}`
      const signedPct = `${pct >= 0 ? "+" : ""}${pct}%`
      parts.push(
        language.t("model.baseline.deltaTooltip", {
          baseline: base.name,
          delta: signed,
          percent: signedPct,
        }),
      )
    }
    if (props.calibratable) {
      parts.push(language.t(isBase() ? "model.baseline.clickToClear" : "model.baseline.clickToSet"))
    }
    return parts.join("\n")
  }

  const handleClick = (event: MouseEvent) => {
    if (!props.calibratable || !hasScore()) return
    event.preventDefault()
    event.stopPropagation()
    baseline.toggle({ key: props.modelKey, name: props.modelName, score: props.score! })
  }

  const content = (
    <span
      class="inline-flex shrink-0 items-center gap-1.5 select-none"
      classList={{
        "rounded px-1 py-0.5 transition-colors hover:bg-v2-overlay-simple-overlay-hover":
          Boolean(props.calibratable && hasScore()),
        "bg-v2-state-bg-info": isBase(),
      }}
      style={isBase() ? { "box-shadow": "inset 0 0 0 1px var(--v2-state-border-info)" } : undefined}
      title={tooltipText()}
      data-testid="model-intelligence-meter"
    >
      {/* Battery-style 4-cell intelligence gauge */}
      <span
        class="inline-flex shrink-0 items-center"
        style={{ opacity: hasScore() ? 1 : 0.45 }}
        aria-hidden="true"
      >
        <span
          class="inline-flex h-[13px] w-[26px] items-center gap-[1.5px] rounded-[3px] p-[2px]"
          style={{
            border: `1.5px solid ${tier().borderColor}`,
            "background-color": tier().shellBg,
          }}
        >
          <For each={SEGMENTS}>
            {(index) => (
              <span
                class="h-full flex-1 rounded-[1px]"
                style={{
                  "background-color":
                    index <= tier().bars ? tier().fillColor : "var(--v2-border-border-muted)",
                }}
              />
            )}
          </For>
        </span>
        <span
          class="h-[6px] w-[2.5px] rounded-r-[1.5px]"
          style={{
            "background-color": tier().bars > 0 ? tier().fillColor : "var(--v2-border-border-base)",
          }}
        />
      </span>

      <span
        class="w-[30px] text-right font-mono text-[11px] leading-none tabular-nums"
        classList={{ "font-semibold": hasScore() }}
        style={{ color: tier().textColor }}
      >
        {hasScore() ? props.score!.toFixed(1) : "—"}
      </span>

      <Show when={baseline.current()}>
        <span class="inline-flex w-[48px] justify-end font-mono text-[10px] leading-none tabular-nums">
          <Show
            when={isBase()}
            fallback={
              <Show when={delta() !== undefined}>
                {(() => {
                  const d = delta()!
                  const stronger = d >= 0.5
                  const weaker = d <= -0.5
                  const sign = d > 0 ? "+" : ""
                  return (
                    <span
                      class="rounded px-1 py-0.5"
                      classList={{
                        "bg-v2-state-bg-success text-v2-state-fg-success font-semibold": stronger,
                        "bg-v2-state-bg-danger text-v2-state-fg-danger font-medium": weaker,
                        "text-v2-text-text-faint": !stronger && !weaker,
                      }}
                    >
                      {`${sign}${d.toFixed(1)}`}
                    </span>
                  )
                })()}
              </Show>
            }
          >
            <span class="rounded bg-v2-state-bg-info px-1 py-0.5 font-sans text-[10px] font-semibold text-v2-state-fg-info">
              {language.t("model.baseline.tag")}
            </span>
          </Show>
        </span>
      </Show>
    </span>
  )

  return (
    <Show when={props.calibratable && hasScore()} fallback={content}>
      <button
        type="button"
        class="inline-flex shrink-0 cursor-pointer items-center border-0 bg-transparent p-0 text-left"
        onMouseDown={(event) => event.stopPropagation()}
        onClick={handleClick}
        aria-pressed={isBase()}
      >
        {content}
      </button>
    </Show>
  )
}

export const BaselineChip: Component = () => {
  const language = useLanguage()
  const baseline = useModelBaseline()

  return (
    <Show
      when={baseline.current()}
      fallback={
        <span class="inline-flex items-center text-11-regular text-v2-text-text-faint">
          {language.t("model.baseline.hint")}
        </span>
      }
    >
      {(current) => (
        <span class="inline-flex items-center gap-1 rounded-md border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 px-2 py-0.5 text-11-medium text-v2-text-text-base">
          <span class="text-v2-text-text-muted">{language.t("model.baseline.activeLabel")}:</span>
          <span class="max-w-[140px] truncate">{current().name}</span>
          <span class="font-mono text-v2-text-text-muted tabular-nums">({current().score.toFixed(1)})</span>
          <button
            type="button"
            class="ml-0.5 inline-flex cursor-pointer items-center border-0 bg-transparent p-0 text-v2-text-text-muted hover:text-v2-text-text-base"
            aria-label={language.t("model.baseline.clear")}
            title={language.t("model.baseline.clear")}
            onClick={() => baseline.clear()}
          >
            <Icon name="close" size="small" />
          </button>
        </span>
      )}
    </Show>
  )
}
