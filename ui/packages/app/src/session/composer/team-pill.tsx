import { Popover } from "@kobalte/core/popover"
import { MenuScroll } from "@opencode/ui/menu-scroll"
import { createOverlayFocus } from "@opencode/ui/context/overlay-focus"
import { For, Show, createSignal, onMount, untrack } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { composerLanePlacement, useComposerLaneAlignment } from "./composer-lane"
import { pillLabel, readTeams, switchInput, teamOptions } from "./team-pill-machine"

/**
 * SessionTeamPill is the hand-over control in the composer lane.
 *
 * Switching is a person's decision, never the program's: a lead runs out of room
 * or out of credit and someone points the session at another team. The next turn
 * reads the new columns and the incoming lead sees the whole conversation, which
 * is why nothing here is saved or summarised — inheritance is the design.
 *
 * The pill stays hidden while no team is configured: an empty menu would only ask
 * a question the deployment cannot answer.
 */
export function SessionTeamPill(props: { sessionID?: string; team?: string }) {
  const language = useLanguage()
  const sdk = useServerSDK()
  const alignment = useComposerLaneAlignment()
  const overlayFocus = createOverlayFocus()

  const [teams, setTeams] = createSignal<ReturnType<typeof readTeams>>([])
  const [state, setState] = createStore({ open: false, current: untrack(() => props.team) ?? "", busy: false })

  let trigger: HTMLButtonElement | undefined

  const load = async () => {
    try {
      const response = await sdk.api.team.list()
      setTeams(readTeams(response))
    } catch {
      // A team list nobody can read is not worth a toast: the pill simply offers
      // nothing, which is the same state as a deployment without teams.
      setTeams([])
    }
  }

  onMount(() => {
    void load()
  })

  const switchTo = async (name: string) => {
    const sessionID = props.sessionID
    if (!sessionID || state.busy) return

    setState({ open: false, busy: true })
    try {
      // 扁平入参：sessionID 归 path，team 归 body，由适配器的 split() 分开。
      await sdk.api.session.team.set(switchInput(sessionID, name))
      setState("current", name)
      showToast({
        title: name
          ? language.t("session.team.switched", { team: name })
          : language.t("session.team.cleared"),
      })
    } catch (error) {
      showToast({ title: language.t("common.requestFailed"), description: formatServerError(error, language.t) })
    } finally {
      setState("busy", false)
    }
  }

  const label = () => pillLabel(state.current, language.t("session.team.none"))

  return (
    <Show when={teams().length > 0}>
      <div
        data-component="session-team-pill"
        class="flex min-w-0 shrink"
        classList={{ "-order-1": alignment() === "end", "order-1": alignment() !== "end" }}
      >
        <Popover
          open={state.open}
          onOpenChange={(open) => {
            overlayFocus.openChanged(open)
            setState("open", open)
            if (open) void load()
          }}
          placement={composerLanePlacement(alignment())}
          gutter={8}
        >
          <Popover.Trigger
            ref={trigger}
            as="button"
            type="button"
            data-slot="session-team-pill"
            data-composer-pill
            aria-label={language.t("session.team.switch")}
          >
            <span dir="auto" class="min-w-0 max-w-[200px] truncate">
              {label()}
            </span>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              data-slot="session-team-panel"
              data-composer-pill-panel
              aria-label={language.t("session.team.switch")}
              onCloseAutoFocus={(event) => overlayFocus.restore(event, trigger)}
            >
              <MenuScroll class="max-h-[240px]" viewportClass="p-1">
                <For each={teamOptions(teams(), state.current).filter((option) => !option.leave)}>
                  {(option) => (
                    <button
                      type="button"
                      data-slot="session-team-row"
                      data-active={option.active}
                      class="flex w-full shrink-0 items-center gap-2 rounded-[4px] px-1.5 py-1 text-left hover:bg-v2-overlay-simple-overlay-hover"
                      onClick={() => void switchTo(option.name)}
                    >
                      <span dir="auto" class="min-w-0 flex-1 truncate text-[13px]">
                        {option.label}
                      </span>
                      <span class="shrink-0 font-mono text-[11px] text-v2-text-text-faint">
                        {option.members}
                      </span>
                    </button>
                  )}
                </For>
                <Show when={state.current}>
                  <button
                    type="button"
                    data-slot="session-team-row"
                    class="flex w-full shrink-0 items-center gap-2 rounded-[4px] px-1.5 py-1 text-left text-v2-text-text-muted hover:bg-v2-overlay-simple-overlay-hover"
                    onClick={() => void switchTo("")}
                  >
                    <span class="min-w-0 flex-1 truncate text-[13px]">{language.t("session.team.leave")}</span>
                  </button>
                </Show>
              </MenuScroll>
            </Popover.Content>
          </Popover.Portal>
        </Popover>
      </div>
    </Show>
  )
}
