import { createEffect, createSignal, onMount } from "solid-js"
import { createResizeObserver } from "@solid-primitives/resize-observer"
import { useLanguage } from "@/runtime/i18n/language"

export function SettingsSearchEmpty(props: { query: string }) {
  const language = useLanguage()
  const [truncated, setTruncated] = createSignal<string>()
  let container: HTMLDivElement | undefined
  let measure: HTMLSpanElement | undefined
  const text = (query: string) => language.t("settings.search.empty.query", { query })

  const update = () => {
    if (!container || !measure) return
    const style = getComputedStyle(container)
    measure.textContent = language.t("settings.search.empty", { query: "" })

    // Measure the available query space independently of its current truncated text.
    const width =
      container.clientWidth -
      parseFloat(style.paddingInlineStart) -
      parseFloat(style.paddingInlineEnd) -
      measure.getBoundingClientRect().width

    const fits = (query: string) => {
      measure.textContent = text(query)

      return measure.getBoundingClientRect().width <= width
    }

    if (fits(props.query)) {
      setTruncated(undefined)

      return
    }

    const characters = Array.from(
      new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(props.query),
      (item) => item.segment,
    )

    let start = 0
    let end = characters.length

    while (start < end) {
      const middle = Math.ceil((start + end) / 2)

      if (fits(`${characters.slice(0, middle).join("").trimEnd()}…`)) {
        start = middle
        continue
      }

      end = middle - 1
    }

    setTruncated(`${characters.slice(0, start).join("").trimEnd()}…`)
  }

  createEffect(update)
  onMount(() => {
    if (!container || !measure) return
    // The measuring text also observes font changes that do not resize the available space.
    createResizeObserver([container, measure], update)
  })

  return (
    <>
      <div
        ref={container}
        class="settings-search-empty"
        role="status"
        aria-label={language.t("settings.search.empty", { query: text(props.query) })}
      >
        {language.rich("settings.search.empty", {
          query: (
            <span class="settings-search-empty-quoted">
              <bdi dir="auto">{text(truncated() ?? props.query)}</bdi>
            </span>
          ),
        })}
      </div>
      <span class="settings-search-empty-measure" aria-hidden="true">
        <span ref={measure} dir="auto" />
      </span>
    </>
  )
}
