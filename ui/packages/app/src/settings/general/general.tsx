import { type Component, For, Show, createEffect, createMemo, createSignal } from "solid-js"
import { createMediaQuery } from "@solid-primitives/media"
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { Badge } from "@opencode/ui/badge"
import { Select } from "@opencode/ui/select"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { Icon } from "@opencode/ui/icon"
import { TimelineDetailControl } from "@/settings/timeline-detail"
import { useLanguage } from "@/runtime/i18n/language"
import { ExternalLink } from "@/runtime/platform/external-link"
import { PluginSettingsSections } from "@/runtime/plugin/settings-page-view"
import {
  type BackgroundActivity,
  type FollowUpBehavior,
  type QuestionSubmitKey,
  type TimelineWidth,
  type WorkspaceDefaultDestination,
  useSettings,
} from "@/settings/model"
import { formatKeybind } from "@/shell/commands/command"
import { SettingsList } from "@/settings/list"
import { SettingsRow } from "@/settings/row"
import { createShellOptions, resolveShellHostOS, type ShellHostOS } from "./behavior"
import {
  createServerDesktopModeController,
  createServerMaxCostController,
  globalConfigDocuments,
  type ShellSettingsController,
} from "./controllers"
import type { ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { errorMessage } from "@/shell/layout/helpers"
import { showToast } from "@/shell/notifications/toast"
import { NavigationSettingsSection } from "@/shell/navigation/settings-page"
import { InterfaceModeSetting } from "./interface-mode"
import { AccountSettings } from "@/settings/account"
import "@/settings/settings.css"

const AutoApprovePermissionsSetting: Component = () => {
  const language = useLanguage()
  const settings = useSettings()

  return (
    <SettingsRow
      title={language.t("command.permissions.autoaccept.enable")}
      description={language.t("settings.permissions.autoAccept.default.description")}
    >
      <div data-action="settings-auto-accept-permissions">
        <Switch
          checked={settings.permissions.autoApproveDefault()}
          onChange={(checked) => settings.permissions.setAutoApproveDefault(checked)}
        />
      </div>
    </SettingsRow>
  )
}

type CodeModeChoice = "off" | "mcp" | "full"

const CodeModeSetting: Component<{ server: ServerConnection.Any }> = (props) => {
  const language = useLanguage()
  const queryClient = useQueryClient()
  const serverCtx = useServerCtx(() => props.server)

  const configQuery = useQuery(() => {
    const ctx = serverCtx()
    return {
      queryKey: ctx ? ctx.sdk.api.config.get.queryKey() : (["config.get", "disconnected"] as const),
      queryFn: ctx ? () => ctx.sdk.api.config.get() : skipToken,
    }
  })

  const currentMode = createMemo<CodeModeChoice>(() => {
    const entries = configQuery.isPending ? undefined : configQuery.data
    if (!entries) return "off"
    const value = globalConfigDocuments(entries)
      .flatMap((entry) => {
        const mode = entry.info.experimental?.codemode
        return mode === "off" || mode === "mcp" || mode === "full" ? [mode] : []
      })
      .at(-1)
    return value ?? "off"
  })

  const updateMutation = useMutation(() => ({
    mutationFn: async (mode: CodeModeChoice) => {
      const ctx = serverCtx()
      if (!ctx) return
      await ctx.sdk.api.experimental.config.update({ codemode: mode })
      await queryClient.invalidateQueries({ queryKey: ctx.sdk.api.config.get.queryKey() })
    },
    onSuccess: () => {
      showToast({
        variant: "success",
        title: language.t("settings.general.row.codemode.saved"),
      })
    },
    onError: (err) => {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
    },
  }))

  const options = createMemo((): { value: CodeModeChoice; label: string }[] => [
    { value: "off", label: language.t("settings.general.row.codemode.option.off") },
    { value: "mcp", label: language.t("settings.general.row.codemode.option.mcp") },
    { value: "full", label: language.t("settings.general.row.codemode.option.full") },
  ])

  const selected = createMemo(() => options().find((item) => item.value === currentMode()) ?? options()[0])

  return (
    <SettingsRow
      title={language.t("settings.general.row.codemode.title")}
      description={language.t("settings.general.row.codemode.description")}
    >
      <div data-action="settings-codemode">
        <Select
          options={options()}
          current={selected()}
          value={(item) => item.value}
          label={(item) => item.label}
          placement="bottom-end"
          gutter={6}
          disabled={updateMutation.isPending}
          onSelect={(option) => {
            if (!option || option.value === currentMode()) return
            updateMutation.mutate(option.value)
          }}
        />
      </div>
    </SettingsRow>
  )
}

const MaxCostUSDSetting: Component<{ server: ServerConnection.Any }> = (props) => {
  const language = useLanguage()
  const controller = createServerMaxCostController(() => props.server)
  const [text, setText] = createSignal("")

  createEffect(() => {
    const val = controller.current()
    setText(val > 0 ? String(val) : "")
  })

  const commit = () => {
    const raw = text().trim()
    const parsed = raw === "" ? 0 : Number(raw)
    if (!Number.isFinite(parsed) || parsed < 0) {
      const current = controller.current()
      setText(current > 0 ? String(current) : "")
      return
    }
    if (parsed !== controller.current()) {
      controller.select(parsed)
    }
  }

  return (
    <SettingsRow
      title={language.t("settings.general.row.maxCostUSD.title")}
      description={language.t("settings.general.row.maxCostUSD.description")}
    >
      <div class="flex items-center gap-1.5" data-action="settings-max-cost-usd">
        <span class="text-12-regular text-v2-text-text-muted">$</span>
        <TextInput
          class="!w-28"
          numeric
          inputMode="decimal"
          value={text()}
          placeholder={language.t("settings.general.row.maxCostUSD.placeholder")}
          onInput={(e) => setText(e.currentTarget.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.currentTarget.blur()
            }
          }}
        />
      </div>
    </SettingsRow>
  )
}

const DESKTOP_BROWSER_CUSTOM = "__custom__"

type DesktopBrowserChoice = {
  id: string
  value: string
  label: string
}

const DesktopModeSettings: Component<{ server: ServerConnection.Any }> = (props) => {
  const language = useLanguage()
  const controller = createServerDesktopModeController(() => props.server)
  const [customMode, setCustomMode] = createSignal(false)
  const [customPath, setCustomPath] = createSignal("")

  const detectedMatch = createMemo(() => {
    const current = controller.current().browser.trim()
    if (!current) return undefined
    return controller.browsers().find((item) => item.path === current)
  })

  createEffect(() => {
    const current = controller.current().browser.trim()
    const matched = detectedMatch()
    if (current !== "" && !matched) {
      setCustomMode(true)
      setCustomPath(current)
    } else {
      setCustomPath(current)
    }
  })

  const options = createMemo((): DesktopBrowserChoice[] => {
    const detected = controller.browsers()
    const first = detected[0]
    const autoLabel = first
      ? language.t("settings.general.row.desktopBrowser.autoWithFirst", { name: first.name })
      : language.t("settings.general.row.desktopBrowser.auto")

    return [
      { id: "auto", value: "", label: autoLabel },
      ...detected.map((item) => ({
        id: item.path,
        value: item.path,
        label: item.name,
      })),
      {
        id: DESKTOP_BROWSER_CUSTOM,
        value: DESKTOP_BROWSER_CUSTOM,
        label: language.t("settings.general.row.desktopBrowser.custom"),
      },
    ]
  })

  const currentChoice = createMemo(() => {
    if (customMode()) {
      return options().find((item) => item.id === DESKTOP_BROWSER_CUSTOM) ?? options()[0]
    }
    const current = controller.current().browser.trim()
    return options().find((item) => item.value === current) ?? options()[0]
  })

  const commitCustomPath = () => {
    const next = customPath().trim()
    if (next === controller.current().browser.trim()) return
    controller.setBrowser(next)
    if (next === "") {
      setCustomMode(false)
    }
  }

  return (
    <>
      <SettingsRow
        title={language.t("settings.general.row.desktopMode.title")}
        description={language.t("settings.general.row.desktopMode.description")}
      >
        <div data-action="settings-desktop-mode">
          <Switch checked={controller.current().enabled} onChange={(checked) => controller.setEnabled(checked)} />
        </div>
      </SettingsRow>

      <SettingsRow
        title={language.t("settings.general.row.desktopBrowser.title")}
        description={
          controller.browsers().length > 0
            ? language.t("settings.general.row.desktopBrowser.description")
            : language.t("settings.general.row.desktopBrowser.noneDetected")
        }
      >
        <div class="flex flex-col items-end gap-2" data-action="settings-desktop-browser">
          <Select
            options={options()}
            current={currentChoice()}
            value={(option) => option.id}
            label={(option) => option.label}
            placement="bottom-end"
            gutter={6}
            onSelect={(option) => {
              if (!option) return
              if (option.id === DESKTOP_BROWSER_CUSTOM) {
                setCustomMode(true)
                return
              }
              setCustomMode(false)
              setCustomPath(option.value)
              if (option.value !== controller.current().browser.trim()) {
                controller.setBrowser(option.value)
              }
            }}
          />
          <Show when={customMode()}>
            <TextInput
              class="!w-72"
              value={customPath()}
              placeholder={language.t("settings.general.row.desktopBrowser.customPlaceholder")}
              onInput={(e) => setCustomPath(e.currentTarget.value)}
              onBlur={commitCustomPath}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.currentTarget.blur()
                }
              }}
            />
          </Show>
          <Show when={!customMode() && detectedMatch()}>
            {(matched) => <span class="text-11-regular text-v2-text-text-muted max-w-72 truncate">{matched().path}</span>}
          </Show>
        </div>
      </SettingsRow>
    </>
  )
}

const WorkspaceDestinationSetting: Component = () => {
  const language = useLanguage()
  const settings = useSettings()

  const options = createMemo((): { value: WorkspaceDefaultDestination; label: string }[] => [
    { value: "last-used", label: language.t("settings.workspaces.default.lastUsed") },
    { value: "local", label: language.t("settings.workspaces.default.local") },
    { value: "new", label: language.t("settings.workspaces.default.new") },
  ])

  return (
    <SettingsRow
      title={language.t("settings.workspaces.default.title")}
      description={language.t("settings.workspaces.default.description")}
    >
      <Select
        data-action="settings-workspace-destination"
        options={options()}
        current={options().find((option) => option.value === settings.workspaces.defaultDestination())}
        value={(option) => option.value}
        label={(option) => option.label}
        placement="bottom-end"
        gutter={6}
        onSelect={(option) => option && settings.workspaces.setDefaultDestination(option.value)}
      />
    </SettingsRow>
  )
}

const PORTABLE_SHELL_DOWNLOADS_BY_OS = {
  windows: [
    {
      key: "settings.general.row.shell.download.portableGit",
      href: "https://git-scm.com/downloads/win",
    },
    {
      key: "settings.general.row.shell.download.pwsh",
      href: "https://github.com/PowerShell/PowerShell/releases",
    },
    {
      key: "settings.general.row.shell.download.msys2",
      href: "https://www.msys2.org/",
    },
    {
      key: "settings.general.row.shell.download.busybox",
      href: "https://frippery.org/busybox/",
    },
  ],
  linux: [
    {
      key: "settings.general.row.shell.download.busyboxLinux",
      href: "https://busybox.net/downloads/binaries/",
    },
    {
      key: "settings.general.row.shell.download.pwshLinux",
      href: "https://github.com/PowerShell/PowerShell/releases",
    },
    {
      key: "settings.general.row.shell.download.gnuBash",
      href: "https://www.gnu.org/software/bash/",
    },
  ],
  darwin: [
    {
      key: "settings.general.row.shell.download.homebrew",
      href: "https://brew.sh/",
    },
    {
      key: "settings.general.row.shell.download.pwshMacos",
      href: "https://github.com/PowerShell/PowerShell/releases",
    },
    {
      key: "settings.general.row.shell.download.gnuBashMacos",
      href: "https://www.gnu.org/software/bash/",
    },
  ],
} as const satisfies Record<ShellHostOS, readonly { key: string; href: string }[]>

const PORTABLE_GUIDE_DESCRIPTION_BY_OS = {
  windows: "settings.general.row.shell.portableGuideDescription",
  linux: "settings.general.row.shell.portableGuideDescriptionLinux",
  darwin: "settings.general.row.shell.portableGuideDescriptionMacos",
} as const satisfies Record<ShellHostOS, string>

export const ShellSetting: Component<{ controller: ShellSettingsController }> = (props) => {
  const language = useLanguage()

  const hostOS = createMemo(() => resolveShellHostOS(props.controller.hostOS(), props.controller.shells()))
  const downloads = createMemo(() => PORTABLE_SHELL_DOWNLOADS_BY_OS[hostOS()])
  const guideDescriptionKey = createMemo(() => PORTABLE_GUIDE_DESCRIPTION_BY_OS[hostOS()])

  const options = createMemo(() =>
    createShellOptions({
      shells: props.controller.shells(),
      current: props.controller.current(),
    }),
  )

  const portableShells = createMemo(() => props.controller.shells().filter((shell) => Boolean(shell.portable)))
  const autoPortableDefault = createMemo(() => portableShells().find((shell) => shell.acceptable))

  const currentOption = createMemo(
    () => options().find((option) => option.value === props.controller.current()) ?? options()[0],
  )

  const activePathInfo = createMemo(() => {
    const selected = currentOption()
    if (!selected) return undefined
    if (selected.id === "auto") {
      const portableDefault = autoPortableDefault()
      if (portableDefault) {
        return { path: portableDefault.path, portable: true }
      }
      return undefined
    }
    if (!selected.path) return undefined
    return { path: selected.path, portable: selected.portable }
  })

  const optionPrimaryTitle = (option: ReturnType<typeof options>[number]) => {
    if (option.id !== "auto") return option.name
    const portableDefault = autoPortableDefault()
    if (portableDefault) {
      return language.t("settings.general.row.shell.autoDefaultPortable", { name: portableDefault.name })
    }
    return language.t("settings.general.row.shell.autoDefault")
  }

  const formatOptionLabel = (option: ReturnType<typeof options>[number]) => {
    if (option.id === "auto") return optionPrimaryTitle(option)

    const base = option.terminalOnly
      ? `${option.name} (${language.t("settings.general.row.shell.terminalOnly")})`
      : option.name

    return option.portable ? `${base} [${language.t("settings.general.row.shell.portableBadge")}]` : base
  }

  return (
    <div class="flex flex-col gap-3">
      <SettingsRow
        align="start"
        title={language.t("settings.general.row.shell.title")}
        description={language.t("settings.general.row.shell.description")}
      >
        <div class="flex flex-col items-end gap-1.5">
          <Select
            data-action="settings-shell"
            options={options()}
            current={currentOption()}
            placement="bottom-end"
            gutter={6}
            contentClass="max-w-[360px]"
            value={(option) => option.id}
            label={formatOptionLabel}
            onSelect={(option) => option && props.controller.select(option.value)}
          >
            {(option) => (
              <div class="flex min-w-0 flex-col gap-0.5 py-0.5">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="text-13-regular text-v2-text-text-base">{optionPrimaryTitle(option)}</span>
                  <Show when={option.portable}>
                    <Badge variant="accent">{language.t("settings.general.row.shell.portableBadge")}</Badge>
                  </Show>
                  <Show when={option.terminalOnly}>
                    <Badge variant="subtle">{language.t("settings.general.row.shell.terminalOnly")}</Badge>
                  </Show>
                </div>
                <Show when={option.path}>
                  <span
                    class="text-11-regular text-v2-text-text-muted break-all"
                    classList={{ "text-v2-text-text-base": option.portable }}
                  >
                    {option.path}
                  </span>
                </Show>
              </div>
            )}
          </Select>

          <Show when={activePathInfo()}>
            {(info) => (
              <div class="flex max-w-80 flex-wrap items-center justify-end gap-1.5 text-right">
                <Show when={info().portable}>
                  <Badge variant="accent">{language.t("settings.general.row.shell.portableBadge")}</Badge>
                </Show>
                <span
                  class="text-11-regular break-all"
                  classList={{
                    "text-v2-text-text-base": info().portable,
                    "text-v2-text-text-muted": !info().portable,
                  }}
                  title={info().path}
                >
                  {info().path}
                </span>
              </div>
            )}
          </Show>
        </div>
      </SettingsRow>

      <Show when={portableShells().length > 0}>
        <div
          data-component="portable-shells-detected"
          class="flex flex-col gap-2 rounded-lg border border-v2-border-accent-base/40 bg-v2-surface-surface-base px-3.5 py-3"
        >
          <div class="flex flex-wrap items-center gap-2">
            <Badge variant="accent">{language.t("settings.general.row.shell.portableBadge")}</Badge>
            <span class="text-12-medium text-v2-text-text-base">
              {language.t("settings.general.row.shell.portableDetectedTitle")}
            </span>
          </div>
          <p class="m-0 text-11-regular text-v2-text-text-muted">
            {language.t("settings.general.row.shell.portableDetectedHint")}
          </p>
          <ul class="m-0 flex list-none flex-col gap-1.5 p-0">
            <For each={portableShells()}>
              {(shell) => (
                <li class="flex flex-col gap-0.5 rounded-md border border-v2-border-border-base bg-v2-background-bg-base/70 px-2.5 py-1.5">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="text-12-medium text-v2-text-text-base">{shell.name}</span>
                    <Show when={!shell.acceptable}>
                      <Badge variant="subtle">{language.t("settings.general.row.shell.terminalOnly")}</Badge>
                    </Show>
                  </div>
                  <code class="select-all break-all text-11-regular text-v2-text-text-muted">{shell.path}</code>
                </li>
              )}
            </For>
          </ul>
        </div>
      </Show>

      <div
        data-component="portable-shells-guide"
        class="flex flex-col gap-2 rounded-lg border border-v2-border-border-base bg-v2-surface-surface-base/60 px-3.5 py-3"
      >
        <div class="text-12-medium text-v2-text-text-base">
          {language.t("settings.general.row.shell.portableGuideTitle")}
        </div>
        <p class="m-0 text-11-regular leading-relaxed text-v2-text-text-muted">
          {language.t(guideDescriptionKey())}
        </p>
        <div class="flex flex-col gap-1">
          <span class="text-11-medium text-v2-text-text-muted">
            {language.t("settings.general.row.shell.portableDownloadsLabel")}
          </span>
          <div class="flex flex-col gap-1">
            <For each={downloads()}>
              {(item) => (
                <ExternalLink
                  href={item.href}
                  class="inline-flex w-fit items-center gap-1 text-11-regular text-v2-text-text-muted no-underline hover:text-v2-text-text-base hover:underline"
                >
                  <span>{language.t(item.key)}</span>
                  <Icon name="arrow-up-right" size="small" />
                </ExternalLink>
              )}
            </For>
          </div>
        </div>
      </div>
    </div>
  )
}

const FollowUpBehaviorSetting: Component = () => {
  const language = useLanguage()
  const settings = useSettings()

  const options = createMemo((): { value: FollowUpBehavior; label: string }[] => [
    { value: "queue", label: language.t("settings.general.row.followUpBehavior.queue") },
    { value: "steer", label: language.t("settings.general.row.followUpBehavior.steer") },
  ])

  return (
    <SettingsRow
      title={language.t("settings.general.row.followUpBehavior.title")}
      description={language.t("settings.general.row.followUpBehavior.description", {
        keybind: formatKeybind("mod+enter", language.t),
      })}
    >
      <Select
        data-action="settings-follow-up-behavior"
        options={options()}
        current={options().find((option) => option.value === settings.general.followUpBehavior())}
        value={(option) => option.value}
        label={(option) => option.label}
        placement="bottom-end"
        gutter={6}
        onSelect={(option) => option && settings.general.setFollowUpBehavior(option.value)}
      />
    </SettingsRow>
  )
}

const QuestionSubmitKeySetting: Component = () => {
  const language = useLanguage()
  const settings = useSettings()

  const options = createMemo((): { value: QuestionSubmitKey; label: string }[] => [
    { value: "enter", label: formatKeybind("enter", language.t) },
    { value: "mod+enter", label: formatKeybind("mod+enter", language.t) },
  ])

  return (
    <SettingsRow
      title={language.t("settings.general.row.questionSubmitKey.title")}
      description={language.t("settings.general.row.questionSubmitKey.description", {
        keybind: formatKeybind(settings.general.questionSubmitKey() === "enter" ? "shift+enter" : "enter", language.t),
      })}
    >
      <Select
        data-action="settings-question-submit-key"
        options={options()}
        current={options().find((option) => option.value === settings.general.questionSubmitKey())}
        value={(option) => option.value}
        label={(option) => option.label}
        placement="bottom-end"
        gutter={6}
        onSelect={(option) => option && settings.general.setQuestionSubmitKey(option.value)}
      />
    </SettingsRow>
  )
}

const BackgroundActivitySetting = () => {
  const language = useLanguage()
  const settings = useSettings()

  const options = createMemo((): { value: BackgroundActivity; label: string }[] => [
    { value: "off", label: language.t("settings.timeline.row.backgroundActivity.off") },
    { value: "left", label: language.t("settings.timeline.row.backgroundActivity.left") },
    { value: "center", label: language.t("settings.timeline.row.backgroundActivity.center") },
    { value: "right", label: language.t("settings.timeline.row.backgroundActivity.right") },
  ])

  return (
    <SettingsRow
      title={language.t("settings.timeline.row.backgroundActivity.title")}
      description={language.t("settings.timeline.row.backgroundActivity.description")}
    >
      <Select
        data-action="settings-background-activity"
        aria-label={language.t("settings.timeline.row.backgroundActivity.title")}
        options={options()}
        current={options().find((option) => option.value === settings.general.backgroundActivity())}
        value={(option) => option.value}
        label={(option) => option.label}
        placement="bottom-end"
        gutter={6}
        onSelect={(option) => option && settings.general.setBackgroundActivity(option.value)}
      />
    </SettingsRow>
  )
}

const TimelineWidthSetting = () => {
  const language = useLanguage()
  const settings = useSettings()

  const options = createMemo((): { value: TimelineWidth; label: string }[] => [
    { value: "focused", label: language.t("settings.timeline.row.width.focused") },
    { value: "comfortable", label: language.t("settings.timeline.row.width.comfortable") },
    { value: "wide", label: language.t("settings.timeline.row.width.wide") },
  ])

  return (
    <SettingsRow
      title={language.t("settings.timeline.row.width.title")}
      description={language.t("settings.timeline.row.width.description")}
    >
      <Select
        data-action="settings-timeline-width"
        aria-label={language.t("settings.timeline.row.width.title")}
        options={options()}
        current={options().find((option) => option.value === settings.general.timelineWidth())}
        value={(option) => option.value}
        label={(option) => option.label}
        placement="bottom-end"
        gutter={6}
        onSelect={(option) => option && settings.general.setTimelineWidth(option.value)}
      />
    </SettingsRow>
  )
}

const LanguageSetting = () => {
  const language = useLanguage()

  const options = createMemo(() =>
    language.locales.map((locale) => ({
      value: locale,
      label: language.label(locale),
    })),
  )

  return (
    <SettingsRow
      title={language.t("settings.general.row.language.title")}
      description={language.t("settings.general.row.language.description")}
    >
      <Select
        data-action="settings-language"
        options={options()}
        placement="bottom-end"
        gutter={6}
        current={options().find((option) => option.value === language.locale())}
        value={(option) => option.value}
        label={(option) => option.label}
        onSelect={(option) => option && language.setLocale(option.value)}
      />
    </SettingsRow>
  )
}

export const SettingsGeneral: Component<{ server?: ServerConnection.Any }> = (props) => {
  const language = useLanguage()
  const settings = useSettings()
  const mobile = createMediaQuery("(max-width: 767px)")

  const GeneralSection = () => (
    <div class="settings-section">
      <h3 class="settings-section-title">{language.t("settings.general.section.general")}</h3>
      <SettingsList>
        <Show when={!settings.general.newNavigation()}>
          <InterfaceModeSetting />
        </Show>
        <LanguageSetting />
        <AccountSettings />

        <WorkspaceDestinationSetting />
        <AutoApprovePermissionsSetting />
        <Show when={props.server}>
          {(server) => (
            <>
              <DesktopModeSettings server={server()} />
              <MaxCostUSDSetting server={server()} />
              <CodeModeSetting server={server()} />
            </>
          )}
        </Show>

        <SettingsRow
          title={language.t("settings.general.row.showCustomAgents.title")}
          description={language.t("settings.general.row.showCustomAgents.description")}
        >
          <div data-action="settings-show-custom-agents">
            <Switch
              checked={settings.general.showCustomAgents()}
              onChange={(checked) => settings.general.setShowCustomAgents(checked)}
            />
          </div>
        </SettingsRow>

        <FollowUpBehaviorSetting />

        <SettingsRow
          title={language.t("settings.general.row.sharedSidePanel.title")}
          description={language.t("settings.general.row.sharedSidePanel.description")}
        >
          <div data-action="settings-shared-side-panel">
            <Switch
              checked={settings.general.sharedSidePanel()}
              onChange={(checked) => settings.general.setSharedSidePanel(checked)}
            />
          </div>
        </SettingsRow>

        <QuestionSubmitKeySetting />

        <PluginSettingsSections page="general" section="general" />

        <Show when={mobile()}>
          <SettingsRow
            title={language.t("settings.general.row.mobileTitlebarBottom.title")}
            description={language.t("settings.general.row.mobileTitlebarBottom.description")}
          >
            <div data-action="settings-mobile-titlebar-bottom">
              <Switch
                checked={settings.general.mobileTitlebarPosition() === "bottom"}
                onChange={(checked) => settings.general.setMobileTitlebarPosition(checked ? "bottom" : "top")}
              />
            </div>
          </SettingsRow>
        </Show>
      </SettingsList>
    </div>
  )

  return (
    <>
      <div class="settings-tab-header">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.tab.preferences")}</h2>
            <span class="text-11-regular text-v2-text-text-muted">
              {language.t("settings.preferences.description")}
            </span>
          </div>
          <div class="settings-tab-header-actions">
            <ExternalLink
              data-action="settings-help-feedback"
              href="https://opencode.ai/desktop-feedback"
              class="inline-flex items-center gap-1.5 text-13-regular text-v2-text-text-muted no-underline hover:text-v2-text-text-base hover:underline"
            >
              {language.t("settings.helpFeedback")}
              <Icon name="arrow-up-right" size="small" />
            </ExternalLink>
          </div>
        </div>
      </div>
      <div class="settings-tab-body settings-tab-body--sectioned">
        <GeneralSection />

        <Show when={settings.general.newNavigation()}>
          <NavigationSettingsSection />
        </Show>

        <section class="settings-section" aria-label={language.t("settings.timeline.title")}>
          <h3 class="settings-section-title">{language.t("settings.timeline.title")}</h3>
          <SettingsList>
            <div class="border-b-[0.5px] border-v2-border-border-base py-5">
              <TimelineDetailControl
                value={settings.general.timelineDetail()}
                onChange={(value) => settings.general.setTimelineDetail(value)}
              />
            </div>
            <TimelineWidthSetting />
            <BackgroundActivitySetting />
            <SettingsRow
              title={language.t("settings.timeline.row.foldUserMessages.title")}
              description={language.t("settings.timeline.row.foldUserMessages.description")}
            >
              <div data-action="settings-fold-user-messages">
                <Switch
                  checked={settings.general.foldUserMessages()}
                  onChange={(checked) => settings.general.setFoldUserMessages(checked)}
                  hideLabel
                >
                  {language.t("settings.timeline.row.foldUserMessages.title")}
                </Switch>
              </div>
            </SettingsRow>
            <SettingsRow
              title={language.t("settings.timeline.row.turnDiffs.title")}
              description={language.t("settings.timeline.row.turnDiffs.description")}
            >
              <div data-action="settings-show-turn-diffs">
                <Switch
                  checked={settings.general.showTurnDiffs()}
                  onChange={(checked) => settings.general.setShowTurnDiffs(checked)}
                />
              </div>
            </SettingsRow>
            <SettingsRow
              title={language.t("settings.timeline.row.wrapCodeBlocks.title")}
              description={language.t("settings.timeline.row.wrapCodeBlocks.description")}
            >
              <div data-action="settings-wrap-code-blocks">
                <Switch
                  checked={settings.general.wrapCodeBlocks()}
                  onChange={(checked) => settings.general.setWrapCodeBlocks(checked)}
                />
              </div>
            </SettingsRow>
          </SettingsList>
        </section>

        <PluginSettingsSections page="general" />
      </div>
    </>
  )
}
