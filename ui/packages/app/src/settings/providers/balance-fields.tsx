import { For, Show } from "solid-js"
import type { SetStoreFunction } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import type { BalanceDraft } from "./balance-form"

const inputClass = "w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5"
export function BalanceFields(props: { draft: BalanceDraft; set: SetStoreFunction<BalanceDraft>; hasToken?: boolean }) {
  const language = useLanguage()
  const choices = ["off", "deepseek", "newapi", "glm-coding"] as const
  return <fieldset class="flex flex-col gap-3 rounded-md border border-v2-border-border-base p-3">
    <legend class="px-1 text-[13px] leading-5">{language.t("balance.title")}</legend>
    <label class="flex flex-col gap-1"><span>{language.t("balance.adapter")}</span>
      <select class={inputClass} value={props.draft.adapter} onChange={(e) => {
        const value = choices.find((x) => x === e.currentTarget.value)
        if (value) props.set({ adapter: value, token: "", clear: false })
      }}><For each={choices}>{(choice) => <option value={choice}>{language.t(`balance.adapter.${choice}`)}</option>}</For></select>
    </label>
    <Show when={props.draft.adapter !== "off"}>
      <p class="text-[13px] leading-5 text-v2-text-text-muted">{language.t(props.draft.adapter === "deepseek" ? "balance.hint.deepseek" : props.draft.adapter === "glm-coding" ? "balance.hint.glm" : "balance.hint.newapi")}</p>
    </Show>
    <Show when={props.draft.adapter === "newapi"}>
      <label class="flex flex-col gap-1">{language.t("balance.endpoint")}<input class={inputClass} value={props.draft.endpoint} onInput={(e) => props.set("endpoint", e.currentTarget.value)} placeholder="https://console.example" /></label>
      <label class="flex flex-col gap-1">{language.t("balance.userID")}<input class={inputClass} value={props.draft.userID} onInput={(e) => props.set("userID", e.currentTarget.value)} /></label>
      <label class="flex flex-col gap-1">{language.t("balance.unit")}<select class={inputClass} value={props.draft.unit} onChange={(e) => props.set("unit", e.currentTarget.value)}><For each={["quota", "CNY", "USD", "credits"]}>{(unit) => <option value={unit}>{unit}</option>}</For></select></label>
      <Show when={props.draft.unit !== "quota"}><label class="flex flex-col gap-1">{language.t("balance.rate")}<input class={inputClass} type="number" min="0.000001" value={props.draft.quotaPerUnit} onInput={(e) => props.set("quotaPerUnit", e.currentTarget.value)} /></label></Show>
    </Show>
    <Show when={props.draft.adapter === "newapi" || props.draft.adapter === "glm-coding"}>
      <label class="flex flex-col gap-1">{language.t("balance.token")}<input type="password" autocomplete="new-password" class={inputClass} value={props.draft.token} placeholder={language.t(props.hasToken ? "balance.token.saved" : "balance.token.empty")} onInput={(e) => props.set({ token: e.currentTarget.value, clear: false })} /></label>
      <label class="flex items-center gap-2"><input type="checkbox" checked={props.draft.clear} onChange={(e) => props.set({ clear: e.currentTarget.checked, token: "" })} />{language.t("balance.token.clear")}</label>
    </Show>
  </fieldset>
}
