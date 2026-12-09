// @vitest-environment happy-dom
import { createSignal } from "solid-js"
import { render } from "solid-js/web"
import { expect, test } from "vitest"
import { I18nProvider, useI18n, type UiI18nSource } from "./i18n"

test("mounted consumers follow a replacement translation source and its optional plural forms", () => {
  const [source, setSource] = createSignal<UiI18nSource>({
    locale: () => "en",
    t: () => "Dismiss",
    plural: () => "",
    pluralForm: () => "custom",
  })
  let sourceReads = 0
  const Label = () => {
    const language = useI18n()
    return (
      <span>
        {language.t("ui.common.dismiss")}:{language.t("ui.common.dismiss")}:{language.pluralForm ? "custom" : "default"}
      </span>
    )
  }
  const host = document.createElement("div")
  const Fixture = () => (
    <I18nProvider
      value={(() => {
        sourceReads += 1
        return source()
      })()}
    >
      <Label />
    </I18nProvider>
  )
  const dispose = render(() => <Fixture />, host)
  try {
    const label = host.querySelector("span")!
    expect(label.textContent).toBe("Dismiss:Dismiss:custom")
    expect(sourceReads).toBe(1)
    setSource({ locale: () => "fr", t: () => "Fermer", plural: () => "" })
    expect(label.textContent).toBe("Fermer:Fermer:default")
    expect(sourceReads).toBe(2)
  } finally {
    dispose()
  }
})
