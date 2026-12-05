import { Button } from "@opencode/ui/button"
import { Dialog, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { Show, createSignal } from "solid-js"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import type { McpScope } from "./editor"

/**
 * Removing asks first.
 *
 * The declaration is the thing that decides what runs, the reader typed it by
 * hand, and there is no undo — so a click that only opens a confirmation is the
 * right shape. It is shared by the project page and the server-wide page, because
 * both list declarations and both must be able to remove one.
 */
export function DialogMcpRemove(props: {
  name: string
  scope: McpScope
  directory: string
  onRemoved: () => void
}) {
  const dialog = useDialog()
  const language = useLanguage()
  const serverSdk = useServerSDK()
  const [failed, setFailed] = createSignal("")

  const remove = () => {
    void serverSdk.api.mcp.server
      .remove({ server: props.name, scope: props.scope, location: { directory: props.directory } })
      .then(() => {
        props.onRemoved()
        dialog.close()
      })
      .catch((error: unknown) => setFailed(formatServerError(error, language.t)))
  }

  return (
    <Dialog fit>
      <DialogHeader>
        <DialogTitleGroup
          title={language.t("settings.mcp.remove.title", { name: props.name })}
          description={
            <div class="flex flex-col gap-2">
              <div>{language.t("settings.mcp.remove.confirmation")}</div>
              <Show when={failed()}>
                <div class="text-11-regular text-v2-text-text-danger">{failed()}</div>
              </Show>
            </div>
          }
        />
      </DialogHeader>
      <DialogFooter>
        <Button type="button" variant="neutral" autofocus onClick={() => dialog.close()}>
          {language.t("common.cancel")}
        </Button>
        <Button type="button" variant="danger" disabled={dialog.closing} onClick={remove}>
          {language.t("settings.mcp.remove.action")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}
