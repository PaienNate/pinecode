import { Dialog, DialogBody, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Show } from "solid-js"
import type { McpToolInfo } from "@opencode/client/promise"
import { useLanguage } from "@/runtime/i18n/language"

/**
 * One tool in full, opened from its row in the editor.
 *
 * The row can only afford a name and one line of the description, and a real server's
 * descriptions run to hundreds of words (GoLand's average is about 300 characters, one of them
 * over 1600). So the row carries the title and this carries the rest: what the tool does, and the
 * arguments it takes, which is the part a reader actually needs before switching it off.
 */
export function DialogMcpTool(props: { server: string; tool: McpToolInfo }) {
  const language = useLanguage()

  return (
    <Dialog size="x-large" fit>
      <DialogHeader>
        <DialogTitleGroup
          title={props.tool.name}
          description={language.t("settings.mcp.editor.tool.belongsTo", { server: props.server })}
        />
      </DialogHeader>
      <DialogBody>
        <div class="flex max-h-[calc(100dvh-140px)] flex-col gap-4 overflow-y-auto px-4 pb-4 sm:max-h-[65dvh]" data-scrollable>
          <Show
            when={props.tool.description}
            fallback={
              <span class="text-13-regular text-v2-text-text-muted">
                {language.t("settings.mcp.editor.tool.noDescription")}
              </span>
            }
          >
            {(description) => <span class="break-words text-13-regular text-v2-text-text-base">{description()}</span>}
          </Show>

          <Show when={props.tool.schema}>
            {(schema) => (
              <div class="flex min-w-0 flex-col gap-2">
                <span class="text-13-regular font-medium text-v2-text-text-base">
                  {language.t("settings.mcp.editor.tool.arguments")}
                </span>
                <pre class="m-0 max-w-full overflow-x-auto rounded-[6px] bg-v2-background-bg-base p-3 font-mono text-11-regular leading-4 text-v2-text-text-base" data-scrollable>
                  {JSON.stringify(schema(), null, 2)}
                </pre>
              </div>
            )}
          </Show>
        </div>
      </DialogBody>
    </Dialog>
  )
}
