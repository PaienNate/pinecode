import { Show } from "solid-js"
import type { SetStoreFunction } from "solid-js/store"
import { Checkbox } from "@opencode/ui/checkbox"
import { Field } from "@opencode/ui/field"
import { Select } from "@opencode/ui/select"
import { TextInput } from "@opencode/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"
import type { BalanceDraft } from "./balance-form"

const STANDARD_ADAPTER_CHOICES = ["off", "deepseek", "newapi", "glm-coding", "commandcode"] as const
const ACP_ADAPTER_CHOICES = ["off", "agy"] as const
const UNIT_CHOICES = ["quota", "CNY", "USD", "credits"] as const

export function BalanceFields(props: {
  draft: BalanceDraft
  set: SetStoreFunction<BalanceDraft>
  hasToken?: boolean
  providerType?: string
}) {
  const language = useLanguage()
  const choices = () =>
    props.providerType === "acp" ? [...ACP_ADAPTER_CHOICES] : [...STANDARD_ADAPTER_CHOICES]

  return (
    <div class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3.5">
      <div class="text-13-medium text-v2-text-text-strong">{language.t("balance.title")}</div>
      <Field>
        <Field.Label>{language.t("balance.adapter")}</Field.Label>
        <Select
          class="!w-full min-w-0"
          appearance="base"
          options={choices()}
          current={choices().includes(props.draft.adapter as never) ? props.draft.adapter : "off"}
          value={(x) => x}
          label={(x) => language.t(`balance.adapter.${x}`)}
          onSelect={(value) => {
            if (value) props.set({ adapter: value, token: "", clear: false })
          }}
        />
      </Field>

      <Show when={props.draft.adapter !== "off"}>
        <p class="m-0 text-12-regular text-v2-text-text-muted">
          {language.t(
            props.draft.adapter === "deepseek"
              ? "balance.hint.deepseek"
              : props.draft.adapter === "glm-coding"
                ? "balance.hint.glm"
                : props.draft.adapter === "commandcode"
                  ? "balance.hint.commandcode"
                  : props.draft.adapter === "agy"
                    ? "balance.hint.agy"
                    : "balance.hint.newapi",
          )}
        </p>
      </Show>

      <Show when={props.draft.adapter === "newapi"}>
        <Field>
          <Field.Label>{language.t("balance.endpoint")}</Field.Label>
          <TextInput
            class="!w-full min-w-0"
            value={props.draft.endpoint}
            placeholder="https://console.example"
            onInput={(e) => props.set("endpoint", e.currentTarget.value)}
          />
        </Field>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field class="min-w-0">
            <Field.Label>{language.t("balance.userID")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              value={props.draft.userID}
              onInput={(e) => props.set("userID", e.currentTarget.value)}
            />
          </Field>
          <Field class="min-w-0">
            <Field.Label>{language.t("balance.unit")}</Field.Label>
            <Select
              class="!w-full min-w-0"
              appearance="base"
              options={[...UNIT_CHOICES]}
              current={UNIT_CHOICES.find((u) => u === props.draft.unit) ?? "quota"}
              value={(x) => x}
              label={(x) => x}
              onSelect={(value) => {
                if (value) props.set("unit", value)
              }}
            />
          </Field>
        </div>
        <Show when={props.draft.unit !== "quota"}>
          <Field>
            <Field.Label>{language.t("balance.rate")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              type="number"
              numeric
              min="0.000001"
              value={props.draft.quotaPerUnit}
              onInput={(e) => props.set("quotaPerUnit", e.currentTarget.value)}
            />
          </Field>
        </Show>
      </Show>

      <Show when={props.draft.adapter === "newapi" || props.draft.adapter === "glm-coding" || props.draft.adapter === "commandcode"}>
        <Field>
          <Field.Label>{language.t("balance.token")}</Field.Label>
          <TextInput
            class="!w-full min-w-0"
            type="password"
            autocomplete="new-password"
            disabled={props.draft.clear}
            value={props.draft.token}
            placeholder={language.t(props.hasToken ? "balance.token.saved" : "balance.token.empty")}
            onInput={(e) => props.set({ token: e.currentTarget.value, clear: false })}
          />
        </Field>
        <Show when={props.hasToken}>
          <Checkbox
            appearance="compact"
            checked={props.draft.clear}
            onChange={(checked) => props.set({ clear: checked, token: "" })}
          >
            {language.t("balance.token.clear")}
          </Checkbox>
        </Show>
      </Show>
    </div>
  )
}
