import { type Component, Match, Show, Switch, createSignal, onMount } from "solid-js"
import type { SkillInfo } from "@opencode/client/promise"
import { Dialog, DialogBody, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Markdown } from "@opencode/session-ui/markdown"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import "@/shell/commands/dialog.css"

// What the reader sees of one skill: the body the model would pull in, which the
// list leaves out so a page load does not read every instruction file.
type SkillView =
  | { status: "loading" }
  | { status: "ready"; skill: SkillInfo }
  | { status: "failed"; message: string }

const scopeLabels = {
  bundled: "settings.extensions.skill.builtin",
  global: "project.settings.extensions.shared",
  project: "project.settings.extensions.added",
} as const

export const DialogSkill: Component<{ name: string; directory?: string }> = (props) => {
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const [view, setView] = createSignal<SkillView>({ status: "loading" })

  onMount(() => {
    void serverSdk.api.skill
      .get({ name: props.name, location: props.directory ? { directory: props.directory } : undefined })
      .then((skill) => setView({ status: "ready", skill }))
      .catch((error) => setView({ status: "failed", message: formatServerError(error, language.t) }))
  })

  const skill = () => {
    const current = view()

    return current.status === "ready" ? current.skill : undefined
  }
  const failure = () => {
    const current = view()

    return current.status === "failed" ? current.message : undefined
  }

  return (
    <Dialog size="x-large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={props.name}
          description={
            <Switch>
              <Match when={skill()}>{(current) => language.t(scopeLabels[current().scope])}</Match>
              <Match when={failure()}>{language.t("settings.extensions.skill.loadFailed")}</Match>
            </Switch>
          }
        />
      </DialogHeader>
      {/* The body is an unpadded, overflow-hidden column; the padding belongs to the
          content and the scrolling to a child of it, as in the notices dialog. */}
      <DialogBody>
        <div class="settings-skill-scroll" data-scrollable>
          <div class="settings-skill">
            <Show when={!skill() && !failure()}>
              <span class="text-13-regular text-v2-text-text-muted">{language.t("common.loading")}</span>
            </Show>
            <Show when={failure()}>
              {(message) => <span class="text-13-regular text-v2-text-text-muted">{message()}</span>}
            </Show>
            <Show when={skill()}>
              {(current) => (
                <>
                  <span class="text-13-regular text-v2-text-text-muted">{current().description}</span>
                  <span class="settings-skill-path">
                    {language.t("settings.extensions.skill.file")}: {current().path}
                  </span>
                  <Show
                    when={current().content.trim() !== ""}
                    fallback={
                      <span class="text-13-regular text-v2-text-text-muted">
                        {language.t("settings.extensions.skill.empty")}
                      </span>
                    }
                  >
                    <Markdown text={current().content} />
                  </Show>
                </>
              )}
            </Show>
          </div>
        </div>
      </DialogBody>
    </Dialog>
  )
}
