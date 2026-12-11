import { Icon } from "@opencode/ui/icon"
import type { SkillInfo } from "@opencode/client/promise"
import { useLanguage } from "@/runtime/i18n/language"
import { usePlatform } from "@/runtime/platform/platform"
import "@/settings/settings.css"

type ConsoleMcpStub = {
  readonly name: string
  readonly href: string
  readonly managed?: boolean
  readonly needsConnection?: boolean
  readonly overridden?: boolean
}

type ConsoleMcpLinksStub = {
  readonly manage: string
  readonly connect?: string
}

// PineCode does not source MCP servers or skills from OpenCode Console.
export function createConsoleSources(_directory: () => string | undefined) {
  return {
    view: (): { status: "ready" } | { status: "error" } => ({ status: "ready" }),
    retry: () => {},
    mcp: (_name: string): ConsoleMcpStub | undefined => undefined,
    managed: (_name: string): ConsoleMcpStub | undefined => undefined,
    links: (_name: string): ConsoleMcpLinksStub | undefined => undefined,
    connect: (_name: string): string | undefined => undefined,
    skill: (_skill: Pick<SkillInfo, "id" | "path">): string | undefined => undefined,
  }
}

/** An extension's name that opens where Console manages it. */
export function ConsoleName(props: { name: string; href: string; class?: string }) {
  const language = useLanguage()
  const platform = usePlatform()

  return (
    <button
      type="button"
      class="settings-console-name"
      aria-label={language.t("settings.extensions.console.manage", { name: props.name })}
      onClick={() => platform.openExternal(props.href)}
    >
      <span class={`settings-extension-name truncate ${props.class ?? ""}`}>{props.name}</span>
      <Icon name="arrow-up-right" />
    </button>
  )
}

/** After a server the user's config replaces Console's with, a link to Console's. */
export function ConsoleReplaced(props: { name: string; href: string }) {
  const language = useLanguage()
  const platform = usePlatform()

  return (
    <button
      type="button"
      class="settings-mcp-source"
      aria-label={language.t("settings.extensions.console.manage", { name: props.name })}
      onClick={() => platform.openExternal(props.href)}
    >
      <span class="truncate">{language.t("settings.extensions.console.replaced")}</span>
      <Icon name="arrow-up-right" />
    </button>
  )
}
