import { useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { Show, createEffect, createMemo, createSignal, onCleanup, untrack } from "solid-js"
import type { ServerVersionInfo } from "@opencode/client/heyapi"
import { writeClipboard } from "@opencode/session-ui/copy"
import { useDialog } from "@opencode/ui/context/dialog"
import { Tooltip } from "@opencode/ui/tooltip"
import { useLanguage } from "@/runtime/i18n/language"
import { usePlatform } from "@/runtime/platform/platform"
import { showToast } from "@/shell/notifications/toast"
import { usePrimaryServerApi } from "@/toolbox/use-toolbox"
import { AnimatedWordmark } from "./animated-wordmark"
import {
  INITIAL_ABOUT_COPY_STATE,
  selectAboutCopyView,
  transitionAboutCopy,
  type AboutCopyEffect,
  type AboutCopyEvent,
} from "./machine"

function formatLocalTimestamp(iso?: string): string {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function SettingsAbout(props: { active: boolean }) {
  const language = useLanguage()
  const platform = usePlatform()
  const dialog = useDialog()
  const queryClient = useQueryClient()
  const primaryServer = usePrimaryServerApi()
  const [copyState, setCopyState] = createSignal(INITIAL_ABOUT_COPY_STATE)
  const copy = createMemo(() => selectAboutCopyView(copyState()))
  let copyTimer: ReturnType<typeof setTimeout> | undefined

  const versionQueryKey = createMemo(() => ["server.version", primaryServer.serverKey()] as const)

  const versionQuery = useQuery(() => {
    const client = primaryServer.api()
    const key = versionQueryKey()
    return {
      queryKey: key,
      enabled: Boolean(client) && props.active,
      staleTime: 60_000,
      queryFn: async (): Promise<ServerVersionInfo> => {
        if (!client) throw new Error("server is not connected")
        return await client.server.version.get()
      },
    }
  })

  const checkUpdateMutation = useMutation(() => ({
    mutationFn: async (): Promise<ServerVersionInfo> => {
      const client = primaryServer.api()
      if (!client) throw new Error("server is not connected")
      return await client.server.version.check()
    },
    onSuccess: (data) => {
      queryClient.setQueryData(versionQueryKey(), data)
      if (data.update.error) {
        showToast({ variant: "error", title: language.t("settings.about.checkUpdateFailed"), description: data.update.error })
      }
    },
    onError: (err) => {
      showToast({
        variant: "error",
        title: language.t("settings.about.checkUpdateFailed"),
        description: err instanceof Error ? err.message : String(err),
      })
    },
  }))

  const versionInfo = createMemo<ServerVersionInfo | undefined>(() =>
    versionQuery.isPending ? undefined : versionQuery.data,
  )
  const version = () => versionInfo()?.version ?? platform.version ?? language.t("settings.about.devVersion")
  const versionLabel = () => language.t("settings.about.version", { version: version() })
  const publishedText = createMemo(() => formatLocalTimestamp(versionInfo()?.publishedAt))
  const commitText = createMemo(() => {
    const info = versionInfo()
    if (!info?.commit) return ""
    return info.dirty ? `${info.commit}-dirty` : info.commit
  })

  const channelMeta = createMemo(() => {
    const ch = versionInfo()?.channel
    if (ch === "stable") {
      return {
        label: language.t("settings.about.channel.stable"),
        cls: "border-v2-state-border-success bg-v2-state-bg-success text-v2-state-fg-success",
      }
    }
    if (ch === "prerelease") {
      return {
        label: language.t("settings.about.channel.prerelease"),
        cls: "border-v2-state-border-warning bg-v2-state-bg-warning text-v2-state-fg-warning",
      }
    }
    if (ch === "dev") {
      return {
        label: language.t("settings.about.channel.dev"),
        cls: "border-v2-state-border-info bg-v2-state-bg-info text-v2-state-fg-info",
      }
    }
    return undefined
  })

  const dispatchCopy = (event: AboutCopyEvent) =>
    untrack(() => {
      const previous = copyState()
      const next = transitionAboutCopy(previous, event)

      if (next.state !== previous) setCopyState(next.state)
      next.effects.forEach(runCopyEffect)
    })

  function runCopyEffect(effect: AboutCopyEffect) {
    if (effect.type === "timer.clear") return clearTimeout(copyTimer)

    if (effect.type === "timer.schedule") {
      clearTimeout(copyTimer)
      copyTimer = setTimeout(() => dispatchCopy({ type: effect.event, attempt: effect.attempt }), effect.delayMs)

      return
    }

    if (effect.type === "toast.failed")
      return showToast({ variant: "error", title: language.t("settings.about.copyVersionFailed") })

    const attempt = effect.attempt
    // Plain-HTTP LAN origins have no `navigator.clipboard`; `writeClipboard` falls back to a selected textarea there.
    void Promise.try(() =>
      platform.writeClipboardText ? platform.writeClipboardText(effect.text).then(() => true) : writeClipboard(effect.text),
    ).then(
      (written) => dispatchCopy({ type: written ? "copy.succeeded" : "copy.failed", attempt }),
      () => dispatchCopy({ type: "copy.failed", attempt }),
    )
  }

  createEffect(() => {
    if (!props.active) dispatchCopy({ type: "hidden" })
  })
  onCleanup(() => dispatchCopy({ type: "disposed" }))

  const showNotices = async () => {
    // The license texts load only when someone reads them.
    const loaded = await import("./notices/dialog").catch(() => undefined)

    if (!loaded) {
      showToast({ variant: "error", title: language.t("settings.about.notices.loadFailed") })

      return
    }

    void dialog.show(() => <loaded.default />)
  }

  return (
    <div class="settings-about-content" data-testid="settings-about-pinecode">
      <div class="flex flex-col items-center gap-3">
        <img
          src="/favicon.svg"
          alt="PineCode"
          width="72"
          height="72"
          class="size-[72px] rounded-2xl shadow-sm"
          data-testid="settings-about-emblem"
        />
        <div class="settings-about-intro">
          <div class="settings-about-version-line gap-2">
            <Tooltip
              value={language.t(copy().copied ? "common.copied" : "ui.message.copy")}
              placement="top"
              forceOpen={copy().forceOpen}
            >
              <button
                type="button"
                class="settings-about-version font-mono"
                disabled={copy().disabled}
                aria-label={language.t(copy().copied ? "common.copied" : "ui.message.copy")}
                onClick={() => dispatchCopy({ type: "copy.requested", text: versionLabel() })}
              >
                <span>
                  {language.rich("settings.about.version", {
                    version: <bdi dir="ltr">{version()}</bdi>,
                  })}
                </span>
              </button>
            </Tooltip>
            <Show when={channelMeta()}>
              {(meta) => (
                <span class={`rounded border px-1.5 py-0.5 text-[10px] font-medium leading-none ${meta().cls}`}>
                  {meta().label}
                </span>
              )}
            </Show>
          </div>

          <Show when={publishedText() || commitText()}>
            <div class="flex flex-wrap items-center justify-center gap-x-3 gap-y-1 text-xs text-v2-text-text-faint">
              <Show when={publishedText()}>
                <span>{language.t("settings.about.publishedAt", { time: publishedText() })}</span>
              </Show>
              <Show when={commitText()}>
                <span class="font-mono">{language.t("settings.about.commit", { commit: commitText() })}</span>
              </Show>
              <Show when={versionInfo()?.goVersion}>
                <span class="font-mono">{versionInfo()?.goVersion}</span>
              </Show>
            </div>
          </Show>

          <div class="flex flex-wrap items-center justify-center gap-2 pt-1">
            <button
              type="button"
              disabled={checkUpdateMutation.isPending || !primaryServer.api()}
              onClick={() => void checkUpdateMutation.mutateAsync()}
              class="rounded-md border border-border-weak-base bg-v2-background-bg-layer-01 px-2.5 py-1 text-xs text-v2-text-text-base transition-colors hover:bg-v2-background-bg-layer-02 disabled:opacity-50"
            >
              {checkUpdateMutation.isPending
                ? language.t("settings.about.checkingUpdate")
                : language.t("settings.about.checkUpdate")}
            </button>

            <Show when={versionInfo()?.update}>
              {(upd) => (
                <Show
                  when={upd().hasUpdate && upd().latestVersion}
                  fallback={
                    <Show when={upd().checked && !upd().error}>
                      <span class="text-xs text-v2-text-text-faint">
                        {upd().latestVersion
                          ? language.t("settings.about.upToDate")
                          : language.t("settings.about.noReleaseYet")}
                      </span>
                    </Show>
                  }
                >
                  <span class="inline-flex items-center gap-1.5 rounded-md border border-v2-state-border-info bg-v2-state-bg-info px-2 py-0.5 text-xs text-v2-state-fg-info">
                    <span>{language.t("settings.about.updateAvailable", { version: upd().latestVersion ?? "" })}</span>
                    <Show when={upd().releaseUrl}>
                      <a
                        href={upd().releaseUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="font-medium underline"
                      >
                        {language.t("settings.about.viewRelease")}
                      </a>
                    </Show>
                  </span>
                </Show>
              )}
            </Show>
          </div>

          <p>{language.t("settings.about.license")}</p>
        </div>
      </div>

      <AnimatedWordmark active={props.active} />

      <div class="settings-about-details">
        <p>{language.t("settings.about.description")}</p>
        <p>{language.t("settings.about.upstream")}</p>
        <p>
          <button
            type="button"
            class="settings-about-link"
            data-action="settings-about-notices"
            onClick={() => void showNotices()}
          >
            {language.t("settings.about.notices.title")}
          </button>
        </p>
      </div>
    </div>
  )
}
