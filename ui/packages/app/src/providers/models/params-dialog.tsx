import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Switch } from "@opencode/ui/switch"
import { TextField } from "@opencode/ui/text-field"
import { type Component, Show, createSignal, onMount } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import "@/shell/commands/dialog.css"

// One logical model's settings, the panel the Models page opens per row.
//
// The context window is the field that matters most and the one no provider may
// answer: an OpenAI-compatible endpoint replying with ids only says nothing about
// it, and compaction has to measure against something. So the field shows what
// the provider or the built-in catalog reports and offers to pin that number;
// left empty, that order stays in charge.

type ParamsView = { status: "loading" } | { status: "ready" } | { status: "saving" } | { status: "failed"; message: string }

// Numeric fields are text, so an emptied box is a number the reader cleared
// rather than a zero that looks like one.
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

// A box holding 0 says "not set", because 0 is what the file stores for it.
const textOf = (value: number | undefined) => (value && value > 0 ? String(value) : "")

export const DialogModelParams: Component<{ model: string; name: string; provider: string }> = (props) => {
  const language = useLanguage()
  const dialog = useDialog()
  const serverSdk = useServerSDK()

  const [view, setView] = createSignal<ParamsView>({ status: "loading" })
  const [draft, setDraft] = createStore<Draft>(emptyDraft())
  // What the provider's listing or the catalog reports, which the editor offers
  // as the value to pin. 0 means neither says.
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
          // Streaming is the default, so only an explicit false turns it off.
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

    void serverSdk.api.model.config
      .update({
        model: props.model,
        // 0 clears a number, which is how the file spells "not set".
        max_context_tokens: number(draft.maxContextTokens),
        max_tokens: number(draft.maxTokens),
        temperature: number(draft.temperature),
        multimodal: draft.multimodal,
        stream: draft.stream,
        reasoning_levels: draft.reasoningLevels
          .split(",")
          .map((level) => level.trim())
          .filter((level) => level !== ""),
        reasoning_default: draft.reasoningDefault.trim(),
        allow_reasoning_off: draft.allowReasoningOff,
        toolset: draft.toolset.trim(),
      })
      .then(
        () => dialog.close(),
        (error) => {
          setView({ status: "failed", message: formatServerError(error, language.t) })
          showToast({ title: language.t("common.requestFailed"), description: formatServerError(error, language.t) })
        },
      )
  }

  return (
    <Dialog size="large" fit>
      <DialogHeader>
        <DialogTitleGroup title={props.name} description={props.provider} />
      </DialogHeader>
      <DialogBody>
        <div class="flex min-h-0 flex-1 flex-col overflow-y-auto" data-scrollable>
          <div class="flex flex-col gap-4 px-4 pb-4">
            <Show when={failure()}>{(message) => <p class="text-13-regular text-v2-text-text-muted">{message()}</p>}</Show>

            <div class="flex flex-col gap-1">
              <TextField
                label={language.t("settings.models.params.context.label")}
                description={language.t("settings.models.params.context.description")}
                value={draft.maxContextTokens}
                onChange={(value) => setDraft("maxContextTokens", value)}
                inputMode="numeric"
                placeholder={reported() > 0 ? String(reported()) : language.t("settings.models.params.context.default")}
              />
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

            <TextField
              label={language.t("settings.models.params.maxTokens.label")}
              description={language.t("settings.models.params.maxTokens.description")}
              value={draft.maxTokens}
              onChange={(value) => setDraft("maxTokens", value)}
              inputMode="numeric"
            />

            <TextField
              label={language.t("settings.models.params.temperature.label")}
              description={language.t("settings.models.params.temperature.description")}
              value={draft.temperature}
              onChange={(value) => setDraft("temperature", value)}
              inputMode="decimal"
            />

            <Switch
              checked={draft.multimodal}
              description={language.t("settings.models.params.multimodal.description")}
              onChange={(checked) => setDraft("multimodal", checked)}
            >
              {language.t("settings.models.params.multimodal.label")}
            </Switch>

            <Switch
              checked={draft.stream}
              description={language.t("settings.models.params.stream.description")}
              onChange={(checked) => setDraft("stream", checked)}
            >
              {language.t("settings.models.params.stream.label")}
            </Switch>

            <TextField
              label={language.t("settings.models.params.reasoningLevels.label")}
              description={language.t("settings.models.params.reasoningLevels.description")}
              value={draft.reasoningLevels}
              onChange={(value) => setDraft("reasoningLevels", value)}
            />

            <TextField
              label={language.t("settings.models.params.reasoningDefault.label")}
              description={language.t("settings.models.params.reasoningDefault.description")}
              value={draft.reasoningDefault}
              onChange={(value) => setDraft("reasoningDefault", value)}
            />

            <Switch
              checked={draft.allowReasoningOff}
              description={language.t("settings.models.params.reasoningOff.description")}
              onChange={(checked) => setDraft("allowReasoningOff", checked)}
            >
              {language.t("settings.models.params.reasoningOff.label")}
            </Switch>

            <TextField
              label={language.t("settings.models.params.toolset.label")}
              description={language.t("settings.models.params.toolset.description")}
              value={draft.toolset}
              onChange={(value) => setDraft("toolset", value)}
            />
          </div>
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" onClick={() => dialog.close()} disabled={busy()}>
          {language.t("common.cancel")}
        </Button>
        <Button onClick={save} disabled={busy() || view().status === "loading"} aria-busy={busy()}>
          {language.t(busy() ? "common.saving" : "common.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
