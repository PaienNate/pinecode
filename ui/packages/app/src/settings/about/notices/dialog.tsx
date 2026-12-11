import { For, Show } from "solid-js"
import { Dialog, DialogBody, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { useLanguage } from "@/runtime/i18n/language"
import { ExternalLink } from "@/runtime/platform/external-link"
import { notices } from "./notices"

export default function DialogThirdPartyNotices() {
  const language = useLanguage()

  return (
    <Dialog size="x-large">
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("settings.about.notices.title")}
          description={language.t("settings.about.notices.description")}
        />
      </DialogHeader>
      <DialogBody>
        <div class="settings-notices-scroll" data-scrollable>
          <div class="settings-notices">
            <For each={notices}>
              {(entry) => (
                <section class="settings-notice">
                  <div class="settings-notice-heading">
                    <Show when={entry.url} fallback={entry.name}>
                      {(url) => <ExternalLink href={url()}>{entry.name}</ExternalLink>}
                    </Show>
                    <span>{entry.license}</span>
                  </div>
                  <p>{entry.detailKey ? language.t(entry.detailKey) : entry.detail}</p>
                  <Show when={entry.notice}>{(notice) => <pre>{notice()}</pre>}</Show>
                  <details>
                    <summary>{language.t("settings.about.notices.license")}</summary>
                    <pre>{entry.text}</pre>
                  </details>
                </section>
              )}
            </For>
          </div>
        </div>
      </DialogBody>
    </Dialog>
  )
}
