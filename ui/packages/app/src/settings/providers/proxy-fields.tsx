import { createEffect, createSignal, untrack } from "solid-js"
import { Field } from "@opencode/ui/field"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"

function isProxyKeyword(value: string, kw: "none" | "inherit"): boolean {
  return value.trim().toLowerCase() === kw
}

/**
 * Edits a provider's proxy route:
 * - empty / "inherit": follow environment proxy (HTTPS_PROXY / HTTP_PROXY / NO_PROXY)
 * - "none": connect directly (ignore system proxy)
 * - proxy URL (http, https, socks5, socks5h)
 */
export function ProxyFields(props: { value: string; onChange: (next: string) => void }) {
  const language = useLanguage()
  const direct = () => isProxyKeyword(props.value, "none")
  const [beforeDirect, setBeforeDirect] = createSignal(untrack(() => (direct() ? "" : props.value)))

  createEffect(() => {
    if (!direct()) setBeforeDirect(props.value)
  })

  const urlText = () => (direct() || isProxyKeyword(props.value, "inherit") ? "" : props.value)

  return (
    <div class="flex flex-col gap-3">
      <div class="flex items-center justify-between gap-3">
        <div class="flex flex-col gap-0.5">
          <span class="text-12-medium text-v2-text-text-strong">
            {language.t("settings.providers.proxy.direct")}
          </span>
          <span class="text-12-regular text-v2-text-text-muted">
            {language.t("settings.providers.proxy.directHint")}
          </span>
        </div>
        <Switch
          checked={direct()}
          onChange={(checked) => props.onChange(checked ? "none" : beforeDirect())}
          aria-label={language.t("settings.providers.proxy.direct")}
        />
      </div>
      <Field>
        <Field.Label tooltip={language.t("settings.providers.proxy.urlHint")}>
          {language.t("settings.providers.proxy.url")}
        </Field.Label>
        <TextInput
          class="!w-full min-w-0"
          disabled={direct()}
          autocomplete="off"
          spellcheck={false}
          placeholder={language.t(
            direct()
              ? "settings.providers.proxy.placeholderDirect"
              : "settings.providers.proxy.placeholderSystem",
          )}
          value={urlText()}
          onInput={(e) => props.onChange(e.currentTarget.value)}
        />
      </Field>
    </div>
  )
}
