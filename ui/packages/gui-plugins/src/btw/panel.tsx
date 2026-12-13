import { createEffect, createMemo, createSignal, For, Match, onCleanup, Show, Switch } from "solid-js"
import { Button } from "@opencode/ui/button"
import { useI18n } from "@opencode/ui/context/i18n"
import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { TextShimmer } from "@opencode/ui/text-shimmer"
import { Tooltip } from "@opencode/ui/tooltip"
import { showToast } from "@opencode/ui/toast"
import { createCopyFeedback } from "@opencode/session-ui/copy"
import { Markdown } from "@opencode/session-ui/markdown"
import { usePlugin, type MountedSession } from "@opencode/plugin/gui"
import type { BtwFailure } from "./machine"
import type { BtwModel } from "./model"

export default function SessionBtwPanel(props: { btw: BtwModel; session: MountedSession; id: string }) {
  const ctx = usePlugin()
  const i18n = useI18n()
  const view = createMemo(() => props.btw.view(props.session, props.id))

  const chat = createMemo(() => {
    const current = view()

    return current.phase === "loading" || current.phase === "missing" ? undefined : current
  })

  const running = createMemo(() => view().phase === "running")

  const failure = createMemo(() => {
    const current = view()

    return current.phase === "failed" ? current.failure : undefined
  })

  const answered = createMemo(() => {
    const current = view()

    return current.phase === "answered" ? current : undefined
  })

  const question = () => chat()?.question

  const failureDetail = (value: BtwFailure) => {
    if (value.reason === "empty") return ctx.t("error.empty")

    if (value.reason === "error") return value.message

    return undefined
  }

  const timefmt = createMemo(() => new Intl.DateTimeFormat(i18n.locale(), { timeStyle: "short" }))
  const numfmt = createMemo(() => new Intl.NumberFormat(i18n.locale()))

  const agentLabel = createMemo(() => {
    const agent = chat()?.agent

    return agent ? agent[0]?.toUpperCase() + agent.slice(1) : ""
  })

  const modelLabel = createMemo(() => {
    const model = chat()?.model

    if (!model) return ""
    const ref = props.session.directory ? { directory: props.session.directory } : undefined
    const models = props.session.server.data.location.model.list(ref)

    const found = models?.findLast(
      (item) => item.providerID === model.providerID && item.id === model.id && item.status !== "deprecated",
    )

    const name = found?.name ?? model.id

    if (!model.variant || model.variant === "default") return name

    return i18n.t("ui.message.modelVariant", {
      model: name,
      variant: model.variant[0]?.toUpperCase() + model.variant.slice(1),
    })
  })

  const userMeta = createMemo(() => [agentLabel(), modelLabel()].filter(Boolean).join("\u00A0\u00B7\u00A0"))

  const stamp = createMemo(() => {
    const created = chat()?.created

    return created !== undefined ? timefmt().format(created) : ""
  })

  const durationLabel = createMemo(() => {
    const ms = answered()?.duration

    if (ms === undefined || !(ms >= 0)) return ""
    const total = Math.round(ms / 1000)

    if (total < 60) return i18n.t("ui.message.duration.seconds", { count: numfmt().format(total) })

    return i18n.t("ui.message.duration.minutesSeconds", {
      minutes: numfmt().format(Math.floor(total / 60)),
      seconds: numfmt().format(total % 60),
    })
  })

  const answerMeta = createMemo(() => [agentLabel(), modelLabel(), durationLabel()].filter(Boolean).join(" \u00B7 "))

  type FollowUpTurn = { question: string; answer?: string; error?: string; loading?: boolean }
  const [followUps, setFollowUps] = createSignal<FollowUpTurn[]>([])
  const [draft, setDraft] = createSignal("")
  let activeFollowUpAbort: AbortController | undefined

  createEffect(() => {
    void props.id
    activeFollowUpAbort?.abort()
    activeFollowUpAbort = undefined
    setFollowUps([])
    setDraft("")
  })
  onCleanup(() => activeFollowUpAbort?.abort())

  const submitFollowUp = () => {
    const q = draft().trim()
    const base = answered()
    if (!q || !base || !props.session.id) return
    if (followUps().some((t) => t.loading)) return

    const history: Array<{ role: "user" | "assistant"; content: string }> = [
      { role: "user", content: base.question },
      { role: "assistant", content: base.answer },
    ]
    for (const turn of followUps()) {
      if (turn.answer) {
        history.push({ role: "user", content: turn.question })
        history.push({ role: "assistant", content: turn.answer })
      }
    }

    const idx = followUps().length
    setDraft("")
    setFollowUps((prev) => [...prev, { question: q, loading: true }])

    activeFollowUpAbort?.abort()
    const controller = new AbortController()
    activeFollowUpAbort = controller

    void props.session.server.client.session
      .generate(
        {
          sessionID: props.session.id,
          prompt: q,
          history,
        },
        { signal: AbortSignal.any([ctx.signal, controller.signal]) },
      )
      .then(
        (reply) => {
          if (controller.signal.aborted) return
          const text = reply.text?.trim()
          setFollowUps((prev) =>
            prev.map((item, i) =>
              i === idx
                ? text
                  ? { ...item, answer: text, loading: false }
                  : { ...item, error: ctx.t("error.empty"), loading: false }
                : item,
            ),
          )
        },
        (cause) => {
          if (controller.signal.aborted) return
          const msg = cause instanceof Error ? cause.message : String(cause)
          setFollowUps((prev) =>
            prev.map((item, i) => (i === idx ? { ...item, error: msg, loading: false } : item)),
          )
        },
      )
  }

  const followUpBusy = createMemo(() => followUps().some((t) => t.loading))

  return (
    <div class="flex h-full min-h-0 flex-col bg-v2-background-bg-base" data-slot="session-btw-panel">
      <div class="min-h-0 flex-1 overflow-y-auto" data-scrollable>
        <div class="min-w-0 w-full max-w-full px-4 pt-6 pb-8 md:max-w-session md:mx-auto md:px-6">
          <div data-component="user-message">
            <div data-slot="user-message-body">
              <div data-slot="user-message-text" dir="auto">
                {question()}
              </div>
            </div>
            <Show when={question()}>
              <div data-slot="user-message-copy-wrapper">
                <span data-slot="user-message-meta-wrap">
                  <Show when={userMeta()}>
                    <span data-slot="user-message-meta" class="text-12-regular text-text-weak cursor-default">
                      {userMeta()}
                    </span>
                  </Show>
                  <Show when={userMeta() && stamp()}>
                    <span data-slot="user-message-meta-sep" class="text-12-regular text-text-weak cursor-default">
                      {"\u00A0\u00B7\u00A0"}
                    </span>
                  </Show>
                  <Show when={stamp()}>
                    <span data-slot="user-message-meta-tail" class="text-12-regular text-text-weak cursor-default">
                      {stamp()}
                    </span>
                  </Show>
                </span>
                <CopyButton
                  text={question()}
                  label={i18n.t("ui.message.copyMessage")}
                  copiedLabel={i18n.t("ui.message.copied")}
                />
              </div>
            </Show>
          </div>

          <Switch>
            <Match when={running()}>
              <div
                data-component="session-working"
                role="status"
                class="flex h-9 items-center pt-3 text-[13px] font-[530] leading-text-compact"
              >
                <TextShimmer text={ctx.t("session.timeline.working")} active />
              </div>
            </Match>
            <Match when={failure()}>
              {(current) => (
                <div class="flex flex-col items-start gap-3 pt-4">
                  <div class="flex flex-col gap-1">
                    <div class="text-13-regular text-text-weak">{ctx.t("error")}</div>
                    <Show when={failureDetail(current())}>
                      {(detail) => <div class="text-12-regular text-text-weak break-words">{detail()}</div>}
                    </Show>
                  </div>
                  <Button size="small" variant="outline" onClick={() => props.btw.retry(props.session, props.id)}>
                    {ctx.t("retry")}
                  </Button>
                </div>
              )}
            </Match>
            <Match when={answered()}>
              {(reply) => (
                <>
                  <div data-component="text-part">
                    <div data-slot="text-part-body">
                      <Markdown text={reply().answer} class="text-14-regular" />
                    </div>
                    <div data-slot="text-part-copy-wrapper">
                      <CopyButton text={reply().answer} label={ctx.t("copy")} copiedLabel={ctx.t("common.copied")} />
                      <Show when={answerMeta()}>
                        <span data-slot="text-part-meta" class="text-12-regular text-text-weak cursor-default">
                          {answerMeta()}
                        </span>
                      </Show>
                    </div>
                  </div>
                  <For each={followUps()}>
                    {(turn) => (
                      <div class="mt-5 flex flex-col gap-3 border-t border-border-weak-base pt-5">
                        <div data-component="user-message">
                          <div data-slot="user-message-body">
                            <div data-slot="user-message-text" dir="auto">
                              {turn.question}
                            </div>
                          </div>
                        </div>
                        <Show when={turn.loading}>
                          <div
                            data-component="session-working"
                            role="status"
                            class="flex h-9 items-center text-[13px] font-[530] leading-text-compact"
                          >
                            <TextShimmer text={ctx.t("session.timeline.working")} active />
                          </div>
                        </Show>
                        <Show when={turn.error}>
                          {(errMsg) => <div class="text-12-regular text-v2-state-fg-danger break-words">{errMsg()}</div>}
                        </Show>
                        <Show when={turn.answer}>
                          {(ans) => (
                            <div data-component="text-part">
                              <div data-slot="text-part-body">
                                <Markdown text={ans()} class="text-14-regular" />
                              </div>
                              <div data-slot="text-part-copy-wrapper">
                                <CopyButton text={ans()} label={ctx.t("copy")} copiedLabel={ctx.t("common.copied")} />
                              </div>
                            </div>
                          )}
                        </Show>
                      </div>
                    )}
                  </For>
                </>
              )}
            </Match>
          </Switch>
        </div>
      </div>
      <Show when={answered()}>
        <div class="shrink-0 border-t border-border-weak-base bg-v2-background-bg-base px-4 py-3 md:px-6">
          <div class="mx-auto flex w-full max-w-full items-center gap-2 md:max-w-session">
            <input
              type="text"
              class="min-w-0 flex-1 rounded-md border border-border-base bg-surface-base px-3 py-1.5 text-13-regular text-text-strong outline-none placeholder:text-text-weak focus:border-border-strong-base"
              placeholder={ctx.t("followup.placeholder")}
              value={draft()}
              disabled={followUpBusy()}
              onInput={(e) => setDraft(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
                  e.preventDefault()
                  submitFollowUp()
                }
              }}
            />
            <Button
              size="small"
              variant="submit"
              disabled={followUpBusy() || !draft().trim()}
              onClick={submitFollowUp}
            >
              {ctx.t("followup.send")}
            </Button>
          </div>
        </div>
      </Show>
    </div>
  )
}

function CopyButton(props: { text?: string; label: string; copiedLabel: string }) {
  const ctx = usePlugin()

  const system = ctx.system

  return (
    <Show when={props.text} keyed>
      {(text) => {
        const copy = createCopyFeedback({
          write: (text: string) => system.copy(text),
          onError: () => showToast({ title: ctx.t("common.requestFailed") }),
        })

        const label = () => (copy.copied() ? props.copiedLabel : props.label)

        return (
          <Tooltip
            appearance="compact"
            value={label()}
            placement="top"
            gutter={4}
            forceOpen={copy.copied() || undefined}
          >
            <IconButton
              size="normal"
              variant="ghost-muted"
              icon={<Icon name={copy.copied() ? "check" : "copy"} />}
              aria-label={label()}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => copy.copy(text)}
            />
          </Tooltip>
        )
      }}
    </Show>
  )
}
