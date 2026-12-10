import { createEffect, createMemo, For, Show } from "solid-js"
import type { Day } from "@opencode/client/heyapi"
import { useLanguage } from "@/runtime/i18n/language"
import "./activity-calendar.css"

export type CalendarMode = "days" | "weeks" | "cumulative"

export function ActivityCalendar(props: {
  days: Day[]
  timezone: string
  mode: CalendarMode
  end?: string
}) {
  const language = useLanguage()
  let scrollRef: HTMLDivElement | undefined

  createEffect(() => {
    if (props.mode === "days" && scrollRef) {
      queueMicrotask(() => {
        if (scrollRef) scrollRef.scrollLeft = scrollRef.scrollWidth
      })
    }
  })

  const cells = createMemo(() => {
    const tz = props.timezone || "UTC"
    const endDate =
      props.end ||
      new Intl.DateTimeFormat("en-CA", {
        timeZone: tz,
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
      }).format(new Date())

    const last = new Date(`${endDate}T12:00:00Z`)
    const first = new Date(last)
    first.setUTCDate(first.getUTCDate() - 364)
    first.setUTCDate(first.getUTCDate() - ((first.getUTCDay() + 6) % 7))

    const lookup = new Map(props.days.map((d) => [d.date, d]))
    const result: {
      date: string
      tokens: number | null
      requests: number
      month: string
    }[] = []

    const monthFmt = new Intl.DateTimeFormat(language.intl(), {
      month: "short",
      timeZone: "UTC",
    })

    for (const current = new Date(first); current <= last; current.setUTCDate(current.getUTCDate() + 1)) {
      const key = current.toISOString().slice(0, 10)
      const d = lookup.get(key)
      result.push({
        date: key,
        tokens: d?.totalTokens ?? null,
        requests: d?.requests ?? 0,
        month: monthFmt.format(current),
      })
    }
    return result
  })

  const maxTokens = createMemo(() => Math.max(1, ...cells().map((c) => c.tokens ?? 0)))

  const weeks = createMemo(() => {
    const all = cells()
    const out: (typeof all)[] = []
    for (let i = 0; i < all.length; i += 7) {
      out.push(all.slice(i, i + 7))
    }
    return out
  })

  const bars = createMemo(() => {
    const allCells = cells()
    const startKey = allCells[0]?.date ?? ""
    let cumulative = props.days
      .filter((d) => d.date < startKey)
      .reduce((n, d) => n + (d.totalTokens ?? 0), 0)

    return weeks().map((week) => {
      const known = week.filter((c) => c.tokens !== null)
      const sum = known.length ? known.reduce((n, c) => n + (c.tokens ?? 0), 0) : null
      cumulative += sum ?? 0
      return {
        date: week[0]?.date ?? "",
        value: props.mode === "cumulative" ? cumulative : sum,
      }
    })
  })

  const barMax = createMemo(() => Math.max(1, ...bars().map((b) => b.value ?? 0)))

  const fmt = (n: number) => new Intl.NumberFormat(language.intl()).format(n)

  const cellLevel = (tokens: number | null, requests: number) => {
    if (tokens && tokens > 0) return `level-${Math.min(4, Math.ceil((tokens / maxTokens()) * 4))}`
    if (requests > 0) return "level-unknown"
    return "level-0"
  }

  return (
    <div class="pine-stats-calendar" data-testid="statistics-calendar">
      <Show
        when={props.mode === "days"}
        fallback={
          <div class="pine-stats-calendar-scroll" data-scrollable>
            <div class="pine-stats-bars" role="img" aria-label={language.t("usage.recorded.calendar.yearCaption")}>
              <For each={bars()}>
                {(b) => (
                  <div
                    class="pine-stats-bar-slot"
                    title={`${b.date} · ${b.value == null ? language.t("balance.unknown") : fmt(b.value)}`}
                  >
                    <span
                      style={{
                        height: `${b.value && b.value > 0 ? Math.max(3, Math.round((b.value / barMax()) * 100)) : 0}%`,
                      }}
                    />
                  </div>
                )}
              </For>
            </div>
          </div>
        }
      >
        <div ref={scrollRef} class="pine-stats-calendar-scroll" data-scrollable>
          <div class="pine-stats-calendar-grid" role="img" aria-label={language.t("usage.recorded.calendar.yearCaption")}>
            <For each={weeks()}>
              {(week, idx) => {
                const showMonth = () => {
                  const i = idx()
                  const all = weeks()
                  const m = week[0]?.month
                  if (!m) return ""
                  if (i === 0 && m === all[2]?.[0]?.month) return m
                  if (i > 0 && m !== all[i - 1]?.[0]?.month) return m
                  return ""
                }
                return (
                  <div class="pine-stats-week">
                    <span class="pine-stats-month">{showMonth()}</span>
                    <For each={week}>
                      {(c) => (
                        <span
                          class={`pine-stats-cell ${cellLevel(c.tokens, c.requests)}`}
                          title={`${c.date} · ${
                            c.tokens == null
                              ? language.t("balance.unknown")
                              : `${fmt(c.tokens)} ${language.t("usage.recorded.tokens")}`
                          } · ${language.t("usage.recorded.requests")}: ${fmt(c.requests)}`}
                        />
                      )}
                    </For>
                  </div>
                )
              }}
            </For>
          </div>
        </div>
      </Show>
      <div class="pine-stats-calendar-caption">
        <span>{language.t("usage.recorded.calendar.yearCaption")}</span>
        <Show when={props.mode === "days"}>
          <span class="pine-stats-legend">
            <span>{language.t("usage.recorded.calendar.less")}</span>
            <i class="pine-stats-cell level-0" />
            <i class="pine-stats-cell level-1" />
            <i class="pine-stats-cell level-2" />
            <i class="pine-stats-cell level-3" />
            <i class="pine-stats-cell level-4" />
            <span>{language.t("usage.recorded.calendar.more")}</span>
          </span>
        </Show>
      </div>
    </div>
  )
}
