import { Icon } from "@opencode/ui/icon"
import { IconButton } from "@opencode/ui/icon-button"
import { Keybind } from "@opencode/ui/keybind"
import { Tooltip } from "@opencode/ui/tooltip"
import { Command, MenuItem, Slot, Style, usePanel, type MountedSession, type Plugin } from "@opencode/plugin/gui"
import { BuiltinPanel, onIdle, type BuiltinLayout, type BuiltinPanelTab } from "@opencode/plugin/gui/builtin"
import { lazy, onCleanup, Suspense } from "solid-js"
import type definition from "./index"

const TAB_ID = "main"

const setup: Plugin.Setup<typeof definition> = (ctx) => {
  const layout = ctx.layout as BuiltinLayout
  const sessions = ctx.sessions

  const TerminalPanel = lazy(() =>
    Promise.all([import("./panel"), import("./terminal.css?inline")]).then(([panel, css]) => {
      ctx.add(Style, css.default)
      return panel
    }),
  )

  onCleanup(onIdle(() => void TerminalPanel.preload()))

  const tabKey = `${ctx.id}:${TAB_ID}`

  const toggle = (session: MountedSession | undefined) => {
    if (!session) return
    if (layout.state(tabKey, session) === "visible") {
      layout.hide(tabKey, session)
      return
    }
    layout.open(tabKey, session, { pane: "bottom" })
  }

  const tab: BuiltinPanelTab = {
    id: TAB_ID,
    get title() {
      return ctx.t("title")
    },
    label: () => (
      <div class="flex items-center gap-1.5">
        <Icon name="terminal" size="small" />
        <span>{ctx.t("title")}</span>
      </div>
    ),
  }

  ctx.add(
    BuiltinPanel,
    (): BuiltinPanel => ({
      id: TAB_ID,
      region: "side",
      mobile: {
        get title() {
          return ctx.t("title")
        },
        order: 45,
        kind: "drawer",
        icon: "terminal",
        cached: true,
      },
      list: (input) => (input.open.includes(TAB_ID) ? [tab] : []),
      closed: () => ({ icon: "terminal" }),
      render: (props) => {
        const panel = usePanel()
        return (
          <div class="flex flex-1 min-h-0 w-full overflow-hidden">
            <Suspense>
              <TerminalPanel session={props.session} visible={panel.visible()} />
            </Suspense>
          </div>
        )
      },
    }),
  )

  ctx.add(Slot, {
    at: "session.header",
    order: 15,
    render: (input) => {
      const visible = () => layout.state(tabKey, input.session) === "visible"
      return (
        <Tooltip
          placement="bottom"
          value={
            <>
              {ctx.t("toggle")}
              <Keybind keys={["Ctrl", "`"]} variant="neutral" />
            </>
          }
        >
          <IconButton
            icon={<Icon name="terminal" />}
            variant="ghost-muted"
            size="large"
            state={visible() ? "pressed" : undefined}
            aria-label={ctx.t("toggle")}
            aria-pressed={visible()}
            onClick={() => toggle(input.session)}
          />
        </Tooltip>
      )
    },
  })

  ctx.add(MenuItem, {
    menu: "session.panel",
    id: "terminal",
    get title() {
      return ctx.t("title")
    },
    icon: "terminal",
    run: () => {
      const current = sessions.current()
      if (current) layout.open(tabKey, current, { pane: "bottom" })
    },
  })

  ctx.add(Command, {
    id: "toggle",
    get title() {
      return ctx.t("toggle")
    },
    bind: "ctrl+`",
    run: () => toggle(sessions.current()),
  })
}

export default setup
