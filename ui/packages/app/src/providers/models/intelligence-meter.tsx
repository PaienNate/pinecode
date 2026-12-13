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
  fillClass: string
  borderClass: string
  textClass: string
}

function batteryTierFor(score: number | undefined): BatteryTier {
  if (score === undefined || !Number.isFinite(score) || score <= 0) {
    return {
      bars: 0,
      fillClass: "bg-v2-border-border-muted",
      borderClass: "border-v2-border-border-muted",
      textClass: "text-v2-text-text-faint",
    }
  }
  if (score >= 52) {
    return {
      bars: 4,
      fillClass: "bg-emerald-500",
      borderClass: "border-emerald-500/60",
      textClass: "text-emerald-600 dark:text-emerald-400 font-medium",
    }
  }
  if (score >= 40) {
    return {
      bars: 3,
      fillClass: "bg-sky-500",
      borderClass: "border-sky-500/60",
      textClass: "text-v2-text-text-base font-medium",
    }
  }
  if (score >= 28) {
    return {
      bars: 2,
      fillClass: "bg-amber-500",
      borderClass: "border-amber-500/60",
      textClass: "text-v2-text-text-muted",
    }
  }
  return {
    bars: 1,
    fillClass: "bg-v2-text-text-faint",
    borderClass: "border-v2-border-border-base",
    textClass: "text-v2-text-text-faint",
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
        "ring-1 ring-v2-border-border-focus bg-v2-overlay-simple-overlay-hover": isBase(),
      }}
      title={tooltipText()}
      data-testid="model-intelligence-meter"
    >
      {/* Battery-style 4-cell intelligence gauge */}
      <span class="inline-flex shrink-0 items-center" aria-hidden="true">
        <span
          class={`inline-flex h-[11px] w-[20px] items-center gap-[1.5px] rounded-[2.5px] border p-[1.5px] ${tier().borderClass}`}
        >
          <For each={SEGMENTS}>
            {(index) => (
              <span
                class="h-full flex-1 rounded-[1px]"
                classList={{
                  [tier().fillClass]: index <= tier().bars,
                  "bg-v2-overlay-simple-overlay-hover": index > tier().bars,
                }}
              />
            )}
          </For>
        </span>
        <span class={`h-[5px] w-[2px] rounded-r-[1px] ${tier().bars > 0 ? tier().fillClass : "bg-v2-border-border-muted"}`} />
      </span>

      <span class={`w-[28px] text-right font-mono text-[11px] leading-none tabular-nums ${tier().textClass}`}>
        {hasScore() ? props.score!.toFixed(1) : "—"}
      </span>

      <Show when={baseline.current()}>
        <span class="inline-flex w-[44px] justify-end font-mono text-[10px] leading-none tabular-nums">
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
                        "bg-emerald-500/12 text-emerald-600 dark:text-emerald-400 font-medium": stronger,
                        "bg-v2-state-bg-danger-subtle text-v2-state-fg-danger": weaker,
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
            <span class="rounded bg-v2-overlay-simple-overlay-hover px-1 py-0.5 font-sans text-[10px] font-medium text-v2-text-text-strong">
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
