import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Field } from "@opencode/ui/field"
import { Loader } from "@opencode/ui/loader"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { type Component, Show, createSignal, onMount } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import "@/shell/commands/dialog.css"

type ParamsView = { status: "loading" } | { status: "ready" } | { status: "saving" } | { status: "failed"; message: string }

type Draft = {
  maxContextTokens: string
  maxTokens: string
  temperature: string
  multimodal: boolean
  stream: boolean
  reasoningLevels: string
  reasoningDefault: string
  allowReasoningOff: boolean
  toolset: string
}

const emptyDraft = (): Draft => ({
  maxContextTokens: "",
  maxTokens: "",
  temperature: "",
  multimodal: false,
  stream: true,
  reasoningLevels: "",
  reasoningDefault: "",
  allowReasoningOff: false,
  toolset: "",
})

const textOf = (value: number | undefined) => (value && value > 0 ? String(value) : "")

export const DialogModelParams: Component<{ model: string; name: string; provider: string }> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const serverSdk = useServerSDK()

  const [view, setView] = createSignal<ParamsView>({ status: "loading" })
  const [draft, setDraft] = createStore<Draft>(emptyDraft())
  const [reported, setReported] = createSignal(0)

  const failure = () => {
    const current = view()
    return current.status === "failed" ? current.message : undefined
  }
  const busy = () => view().status === "saving"

  onMount(() => {
    void serverSdk.api.model.config
      .list()
      .then((body) => {
        const entry = (body?.data ?? []).find((item) => item.params.model === props.model)
        if (!entry) {
          setView({ status: "ready" })
          return
        }

        const params = entry.params
        setReported(entry.reported_context_window)
        setDraft({
          maxContextTokens: textOf(params.max_context_tokens),
          maxTokens: textOf(params.max_tokens),
          temperature: textOf(params.temperature),
          multimodal: params.multimodal === true,
          stream: params.stream !== false,
          reasoningLevels: (params.reasoning_levels ?? []).join(", "),
          reasoningDefault: params.reasoning_default ?? "",
          allowReasoningOff: params.allow_reasoning_off === true,
          toolset: params.toolset ?? "",
        })
        setView({ status: "ready" })
      })
      .catch((error) => setView({ status: "failed", message: formatServerError(error, language.t) }))
  })

  const number = (raw: string) => {
    const parsed = Number(raw.trim())
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 0
  }

  const save = () => {
    if (busy()) return
    setView({ status: "saving" })

    const levels = draft.reasoningLevels
      .split(",")
      .map((level) => level.trim())
      .filter((level) => level !== "")

    void serverSdk.api.model.config
      .update({
        model: props.model,
        max_context_tokens: number(draft.maxContextTokens),
        max_tokens: number(draft.maxTokens),
        temperature: number(draft.temperature),
        multimodal: draft.multimodal,
        stream: draft.stream,
        ...(levels.length > 0 ? { reasoning_levels: levels } : {}),
        reasoning_default: draft.reasoningDefault.trim(),
        allow_reasoning_off: draft.allowReasoningOff,
        toolset: draft.toolset.trim(),
      })
      .then(
        () => {
          showToast({ variant: "success", title: language.t("auth.saved") })
          dialog.close()
        },
        (error) => {
          const msg = formatServerError(error, language.t)
          setView({ status: "failed", message: msg })
          showToast({ variant: "error", title: language.t("common.requestFailed"), description: msg })
        },
      )
  }

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup title={props.name} description={props.provider} />
      </DialogHeader>
      <DialogBody>
        <div class="flex max-h-[68vh] min-h-0 flex-1 flex-col overflow-y-auto" data-scrollable>
          <Show
            when={view().status !== "loading"}
            fallback={
              <div class="flex items-center justify-center gap-2 py-10 text-13-regular text-v2-text-text-muted">
                <Loader />
                <span>{language.t("common.loading")}</span>
              </div>
            }
          >
            <div class="flex flex-col gap-4 px-4 pb-4">
              <Show when={failure()}>
                {(message) => (
                  <p
                    role="alert"
                    class="m-0 rounded-md border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2 text-12-regular text-v2-state-fg-danger"
                  >
                    {message()}
                  </p>
                )}
              </Show>

              <div class="flex flex-col gap-1.5">
                <Field>
                  <Field.Label tooltip={language.t("settings.models.params.context.description")}>
                    {language.t("settings.models.params.context.label")}
                  </Field.Label>
                  <TextInput
                    numeric
                    inputMode="numeric"
                    disabled={busy()}
                    value={draft.maxContextTokens}
                    placeholder={reported() > 0 ? String(reported()) : language.t("settings.models.params.context.default")}
                    onInput={(e) => setDraft("maxContextTokens", e.currentTarget.value)}
                  />
                </Field>
                <Show when={reported() > 0}>
                  <div class="flex items-center gap-2">
                    <span class="text-11-regular text-v2-text-text-muted">
                      {language.t("settings.models.params.context.reported", {
                        tokens: reported().toLocaleString(language.intl()),
                      })}
                    </span>
                    <Button
                      size="small"
                      variant="ghost-muted"
                      onClick={() => setDraft("maxContextTokens", String(reported()))}
                    >
                      {language.t("settings.models.params.context.use", { tokens: reported().toLocaleString(language.intl()) })}
                    </Button>
                  </div>
                </Show>
                <Show when={reported() === 0}>
                  <span class="text-11-regular text-v2-text-text-muted">
                    {language.t("settings.models.params.context.unreported")}
                  </span>
                </Show>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.maxTokens.description")}>
                    {language.t("settings.models.params.maxTokens.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    numeric
                    inputMode="numeric"
                    disabled={busy()}
                    value={draft.maxTokens}
                    onInput={(e) => setDraft("maxTokens", e.currentTarget.value)}
                  />
                </Field>

                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.temperature.description")}>
                    {language.t("settings.models.params.temperature.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    numeric
                    inputMode="decimal"
                    disabled={busy()}
                    value={draft.temperature}
                    onInput={(e) => setDraft("temperature", e.currentTarget.value)}
                  />
                </Field>
              </div>

              <div class="flex flex-col gap-3 rounded-lg border-[0.5px] border-v2-border-border-muted bg-v2-background-bg-layer-01 p-3">
                <Switch
                  checked={draft.multimodal}
                  disabled={busy()}
                  description={language.t("settings.models.params.multimodal.description")}
                  onChange={(checked) => setDraft("multimodal", checked)}
                >
                  {language.t("settings.models.params.multimodal.label")}
                </Switch>

                <Switch
                  checked={draft.stream}
                  disabled={busy()}
                  description={language.t("settings.models.params.stream.description")}
                  onChange={(checked) => setDraft("stream", checked)}
                >
                  {language.t("settings.models.params.stream.label")}
                </Switch>
              </div>

              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.reasoningLevels.description")}>
                    {language.t("settings.models.params.reasoningLevels.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    disabled={busy()}
                    value={draft.reasoningLevels}
                    placeholder="low, medium, high"
                    onInput={(e) => setDraft("reasoningLevels", e.currentTarget.value)}
                  />
                </Field>

                <Field class="min-w-0">
                  <Field.Label tooltip={language.t("settings.models.params.reasoningDefault.description")}>
                    {language.t("settings.models.params.reasoningDefault.label")}
                  </Field.Label>
                  <TextInput
                    class="!w-full min-w-0"
                    disabled={busy()}
                    value={draft.reasoningDefault}
                    onInput={(e) => setDraft("reasoningDefault", e.currentTarget.value)}
                  />
                </Field>
              </div>

              <Switch
                checked={draft.allowReasoningOff}
                disabled={busy()}
                description={language.t("settings.models.params.reasoningOff.description")}
                onChange={(checked) => setDraft("allowReasoningOff", checked)}
              >
                {language.t("settings.models.params.reasoningOff.label")}
              </Switch>

              <Field>
                <Field.Label tooltip={language.t("settings.models.params.toolset.description")}>
                  {language.t("settings.models.params.toolset.label")}
                </Field.Label>
                <TextInput
                  disabled={busy()}
                  value={draft.toolset}
                  onInput={(e) => setDraft("toolset", e.currentTarget.value)}
                />
              </Field>
            </div>
          </Show>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost-muted" onClick={() => dialog.close()} disabled={busy()}>
          {language.t("common.cancel")}
        </Button>
        <Button variant="submit" onClick={save} disabled={busy() || view().status === "loading"} aria-busy={busy()}>
          {language.t(busy() ? "common.saving" : "common.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
