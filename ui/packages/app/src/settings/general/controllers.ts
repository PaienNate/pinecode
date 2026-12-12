import { createEffect, createMemo, createSignal, onMount, untrack, type Accessor } from "solid-js"
import { type ConfigBrowserOption, type ConfigEntry, type ConfigShellOption } from "@opencode/client/promise"
import type { ColorScheme } from "@opencode/ui/theme/context"
import { useTheme } from "@opencode/ui/theme/context"
import {
  monoDefault,
  monoFontFamily,
  monoInput,
  sansDefault,
  sansFontFamily,
  sansInput,
  type ReduceMotion,
  terminalDefault,
  terminalFontFamily,
  terminalInput,
  useSettings,
} from "@/settings/model"
import { usePlatform } from "@/runtime/platform/platform"
import { desktopZoomLevels, type DesktopZoomLevel } from "@/shell/commands/desktop-menu"
import { playSoundById, SOUND_OPTIONS } from "@/shell/notifications/sound"
import { createSoundPreviewController } from "./behavior"
import { type ServerConnection } from "@/runtime/server/registry"
import { useServerCtx } from "@/runtime/server/runtime"
import { useLanguage } from "@/runtime/i18n/language"
import { showToast } from "@/shell/notifications/toast"
import { errorMessage } from "@/shell/layout/helpers"
import {
  createOptimisticSettingState,
  selectSettingMeta,
  selectSettingValue,
  transitionOptimisticSetting,
  type OptimisticSettingEffect,
  type OptimisticSettingEvent,
  type SettingWriteFailure,
} from "./machine"

/**
 * Drives one optimistically written setting. Writes outlive the owner on purpose: a queued choice still reaches the
 * source after Settings closes, and a failure still reports.
 */
export function createOptimisticSetting<T, M, S>(options: {
  /** `undefined` while no source can take the setting; another value reads it again. */
  source: Accessor<S | undefined>
  initial: T
  initialMeta: M
  load: (source: S) => Promise<{ value: T; meta: M }>
  write: (value: T, source: S) => Promise<void> | void
  onError?: (failure: SettingWriteFailure) => void
}) {
  const [state, setState] = createSignal(createOptimisticSettingState<T, M, S>(options.initial, options.initialMeta))
  const timers = new Map<number, ReturnType<typeof setTimeout>>()

  const dispatch = (event: OptimisticSettingEvent<T, M, S>) =>
    untrack(() => {
      const previous = state()
      const next = transitionOptimisticSetting(previous, event)

      if (next.state !== previous) setState(next.state)
      next.effects.forEach(run)
    })

  const settle = (attempt: number, event: OptimisticSettingEvent<T, M, S>) => {
    clearTimeout(timers.get(attempt))
    timers.delete(attempt)
    dispatch(event)
  }

  function run(effect: OptimisticSettingEffect<T, S>) {
    if (effect.type === "notify.error") return options.onError?.(effect.failure)

    const attempt = effect.attempt

    if (effect.type === "load") {
      void Promise.try(() => options.load(effect.source)).then(
        (result) => dispatch({ type: "load.succeeded", attempt, value: result.value, meta: result.meta }),
        () => dispatch({ type: "load.failed", attempt }),
      )

      return
    }

    timers.set(
      attempt,
      setTimeout(() => settle(attempt, { type: "write.timed-out", attempt }), effect.timeoutMs),
    )
    void Promise.try(() => options.write(effect.value, effect.source)).then(
      () => settle(attempt, { type: "write.succeeded", attempt }),
      (cause) => settle(attempt, { type: "write.failed", attempt, message: errorMessage(cause, "") }),
    )
  }

  createEffect(() => dispatch({ type: "source.synced", source: options.source() }))

  return {
    value: () => selectSettingValue(state()),
    meta: () => selectSettingMeta(state()),
    select: (value: T) => dispatch({ type: "write.requested", value }),
  }
}

export function globalConfigDocuments(entries: readonly ConfigEntry[]) {
  const boundary = entries.findIndex((entry) => entry.type === "directory")
  const global = boundary === -1 ? entries : entries.slice(0, boundary)

  return global.filter((entry): entry is Extract<ConfigEntry, { type: "document" }> => entry.type === "document")
}

export function notifyServerSettingError(language: ReturnType<typeof useLanguage>, failure: SettingWriteFailure) {
  showToast({
    variant: "error",
    title: language.t("common.requestFailed"),
    description:
      failure.kind === "timeout"
        ? language.t("home.sessions.load.timeout")
        : failure.message || language.t("common.requestFailed"),
  })
}

export function createServerShellController(server: Accessor<ServerConnection.Any>) {
  const language = useLanguage()
  const serverCtx = useServerCtx(server)
  const [rescanning, setRescanning] = createSignal(false)
  const [rescannedShells, setRescannedShells] = createSignal<ConfigShellOption[] | undefined>(undefined)

  createEffect(() => {
    serverCtx()
    setRescannedShells(undefined)
  })

  // Reads again for the controller a server's new credentials start; a server without one keeps the last value.
  const setting = createOptimisticSetting({
    source: serverCtx,
    initial: "",
    initialMeta: {
      shells: Array.of<ConfigShellOption>(),
      os: undefined as string | undefined,
    },
    load: async (context) => {
      const [entries, shells, info] = await Promise.all([
        context.sdk.api.config.get().catch(() => []),
        context.sdk.api.config.shells().catch(() => []),
        context.sdk.api.server.info().catch(() => undefined),
      ])

      return {
        meta: {
          shells,
          os: info?.os,
        },
        value:
          globalConfigDocuments(entries)
            .flatMap((entry) => (entry.info.shell !== undefined ? [entry.info.shell] : []))
            .at(-1) ?? "",
      }
    },
    write: async (value, context) => {
      await context.sdk.api.experimental.config.update({ shell: value })
    },
    onError: (failure) => notifyServerSettingError(language, failure),
  })

  const rescan = async () => {
    const ctx = serverCtx()
    if (!ctx || rescanning()) return undefined
    setRescanning(true)
    try {
      const shells = await ctx.sdk.api.config.shells()
      setRescannedShells(shells)
      return shells
    } catch (err) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: errorMessage(err, ""),
      })
      return undefined
    } finally {
      setRescanning(false)
    }
  }

  return {
    shells: () => rescannedShells() ?? setting.meta().shells,
    hostOS: () => setting.meta().os,
    current: setting.value,
    select: setting.select,
    rescan,
    rescanning,
  }
}

export function createServerMaxCostController(server: Accessor<ServerConnection.Any>) {
  const language = useLanguage()

  const setting = createOptimisticSetting({
    source: useServerCtx(server),
    initial: 0,
    initialMeta: undefined,
    load: async (context) => {
      const entries = await context.sdk.api.config.get().catch(() => [])
      const value =
        globalConfigDocuments(entries)
          .flatMap((entry) =>
            typeof entry.info.experimental?.max_cost_usd === "number" ? [entry.info.experimental.max_cost_usd] : [],
          )
          .at(-1) ?? 0
      return { value, meta: undefined }
    },
    write: async (value, context) => {
      await context.sdk.api.experimental.config.update({ max_cost_usd: value })
      showToast({
        variant: "success",
        title: language.t("settings.general.row.maxCostUSD.saved"),
      })
    },
    onError: (failure) => notifyServerSettingError(language, failure),
  })

  return {
    current: setting.value,
    select: setting.select,
  }
}

export type DesktopModeSettingValue = {
  enabled: boolean
  browser: string
}

export function createServerDesktopModeController(server: Accessor<ServerConnection.Any>) {
  const language = useLanguage()

  const setting = createOptimisticSetting<DesktopModeSettingValue, ConfigBrowserOption[], NonNullable<ReturnType<ReturnType<typeof useServerCtx>>>>({
    source: useServerCtx(server),
    initial: { enabled: false, browser: "" },
    initialMeta: Array.of<ConfigBrowserOption>(),
    load: async (context) => {
      const [entries, browsers] = await Promise.all([
        context.sdk.api.config.get().catch(() => []),
        context.sdk.api.config.browsers().catch(() => []),
      ])
      const desktop = globalConfigDocuments(entries)
        .flatMap((entry) => (entry.info.desktop !== undefined ? [entry.info.desktop] : []))
        .at(-1)
      return {
        meta: browsers,
        value: {
          enabled: desktop?.enabled ?? false,
          browser: desktop?.browser ?? "",
        },
      }
    },
    write: async (value, context) => {
      await context.sdk.api.experimental.config.update({
        desktop: {
          enabled: value.enabled,
          browser: value.browser,
        },
      })
      showToast({
        variant: "success",
        title: language.t("settings.general.row.desktopMode.saved"),
      })
    },
    onError: (failure) => notifyServerSettingError(language, failure),
  })

  return {
    browsers: setting.meta,
    current: setting.value,
    setEnabled: (enabled: boolean) => setting.select({ ...setting.value(), enabled }),
    setBrowser: (browser: string) => setting.select({ ...setting.value(), browser }),
  }
}

export function createAppearanceSettingsController() {
  const settings = useSettings()
  const platform = usePlatform()
  const language = useLanguage()
  const theme = useTheme()
  const themes = createMemo(() => theme.ids().map((id) => ({ id, name: theme.name(id) })))

  onMount(() => void theme.loadThemes())

  return {
    scheme: {
      current: theme.colorScheme,
      select: (value: ColorScheme) => theme.setColorScheme(value),
    },
    theme: {
      options: themes,
      ids: theme.ids,
      name: theme.name,
      current: createMemo(() => themes().find((option) => option.id === theme.committedThemeId())),
      committedId: theme.committedThemeId,
      mode: theme.mode,
      swatch: theme.swatch,
      select: (option: { id: string } | null) => option && theme.setTheme(option.id),
      selectId: (id: string) => theme.setTheme(id),
      preview: (id: string) => theme.previewTheme(id),
      cancelPreview: () => theme.cancelPreview(),
    },
    zoom: {
      available: () => platform.zoomLevel !== undefined,
      options: [...desktopZoomLevels],
      current: () => platform.zoomLevel?.() ?? 1,
      label: (level: DesktopZoomLevel) => new Intl.NumberFormat(language.intl(), { style: "percent" }).format(level),
      select: (level: DesktopZoomLevel) => void platform.setZoomLevel?.(level),
    },
    reduceMotion: {
      current: settings.appearance.reduceMotion,
      select: (value: ReduceMotion) => settings.appearance.setReduceMotion(value),
    },
    fonts: {
      ui: createMemo(() => ({
        value: sansInput(settings.appearance.uiFont()),
        family: sansFontFamily(settings.appearance.uiFont()),
        placeholder: sansDefault,
      })),
      code: createMemo(() => ({
        value: monoInput(settings.appearance.font()),
        family: monoFontFamily(settings.appearance.font()),
        placeholder: monoDefault,
      })),
      terminal: createMemo(() => ({
        value: terminalInput(settings.appearance.terminalFont()),
        family: terminalFontFamily(settings.appearance.terminalFont()),
        placeholder: terminalDefault,
      })),
      setUI: (value: string) => settings.appearance.setUIFont(value),
      setCode: (value: string) => settings.appearance.setFont(value),
      setTerminal: (value: string) => settings.appearance.setTerminalFont(value),
    },
  }
}

const noneSound = { id: "none", label: "sound.option.none" } as const

export const soundOptions = [noneSound, ...SOUND_OPTIONS]

export type SoundSelectOption = (typeof soundOptions)[number]

export function createSoundSettingsController() {
  const settings = useSettings()
  const preview = createSoundPreviewController(playSoundById)

  const channel = (
    enabled: Accessor<boolean>,
    current: Accessor<string>,
    setEnabled: (value: boolean) => void,
    set: (id: string) => void,
  ) => ({
    current: createMemo(() =>
      enabled() ? (soundOptions.find((option) => option.id === current()) ?? noneSound) : noneSound,
    ),
    highlight: (option: SoundSelectOption | undefined) => {
      if (!option) return
      preview.play(option.id === "none" ? undefined : option.id)
    },
    select: (option: SoundSelectOption | null) => {
      if (!option) return

      if (option.id === "none") {
        setEnabled(false)
        preview.stop()

        return
      }

      setEnabled(true)
      set(option.id)
      preview.play(option.id)
    },
  })

  return {
    agent: channel(
      settings.sounds.agentEnabled,
      settings.sounds.agent,
      (value) => settings.sounds.setAgentEnabled(value),
      (id) => settings.sounds.setAgent(id),
    ),
    permissions: channel(
      settings.sounds.permissionsEnabled,
      settings.sounds.permissions,
      (value) => settings.sounds.setPermissionsEnabled(value),
      (id) => settings.sounds.setPermissions(id),
    ),
    questions: channel(
      settings.sounds.questionsEnabled,
      settings.sounds.questions,
      (value) => settings.sounds.setQuestionsEnabled(value),
      (id) => settings.sounds.setQuestions(id),
    ),
    errors: channel(
      settings.sounds.errorsEnabled,
      settings.sounds.errors,
      (value) => settings.sounds.setErrorsEnabled(value),
      (id) => settings.sounds.setErrors(id),
    ),
  }
}

export type ShellSettingsController = ReturnType<typeof createServerShellController>

export type AppearanceSettingsController = ReturnType<typeof createAppearanceSettingsController>

export type SoundSettingsController = ReturnType<typeof createSoundSettingsController>
