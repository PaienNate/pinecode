import { Button } from "@opencode/ui/button"
import { useDialog } from "@opencode/ui/context/dialog"
import { useFilteredList } from "@opencode/ui/hooks"
import { Icon } from "@opencode/ui/icon"
import { Loader } from "@opencode/ui/loader"
import { Slash } from "@opencode/ui/slash"
import { Switch } from "@opencode/ui/switch"
import type { ModelDoctorReport } from "@opencode/client/heyapi"
import {
  batch,
  type Component,
  createEffect,
  createMemo,
  createSignal,
  For,
  type JSX,
  onCleanup,
  onMount,
  Show,
  untrack,
} from "solid-js"

import { Schema } from "effect"
import { Persistence } from "@/runtime/persistence/schema"
import { useLanguage } from "@/runtime/i18n/language"
import { isFreeModel, useModels } from "@/providers/models/models"
import { useServer } from "@/runtime/server/current"
import { useServerSDK } from "@/runtime/server/client"
import { popularProviders } from "@/providers/catalog/providers"
import { Persist, persisted } from "@/runtime/persistence/storage"
import { SettingsList } from "@/settings/list"
import { SettingsRow } from "@/settings/row"
import { SettingsServerDataScope } from "@/settings/server-scope"
import { CONSOLE_GROUP_KEY, consoleModelGroup, ProviderModelSections } from "@/providers/models/provider-group"
import { DialogSelectModel } from "@/providers/models/select-dialog"
import { DialogModelLeaderboard } from "@/providers/models/leaderboard-dialog"
import { BaselineChip, IntelligenceMeter } from "@/providers/models/intelligence-meter"
import { DialogModelParams, type FallbackModelOption } from "@/providers/models/params-dialog"
import { formatServerError } from "@/runtime/server/errors"
import { showToast } from "@/shell/notifications/toast"
import { LocationProvider } from "@/workspaces/location"
import { SettingsSearchEmpty } from "@/settings/search-empty"
import { SettingsSearchField } from "@/settings/search-field"
import { settingsScroller } from "@/settings/scroller"
import {
  createModelsRevealState,
  revealingModelProvider,
  transitionModelsReveal,
  type ModelsRevealEvent,
} from "./machine"
import { visibilityTargets } from "./visibility-targets"
import { createModelPaint, modelPaintKey } from "@/providers/models/paint"
import { formatContextCompact, ModelCatalogPanel } from "./catalog-panel"
import {
  createDefaultModelController,
  createTitleModelController,
  createTitleModelSelection,
  parseTitleModelRef,
} from "./title-model"

import "@/settings/settings.css"

type ModelItem = ReturnType<ReturnType<typeof useModels>["list"]>[number]

export const ModelProvidersSchema = Schema.Struct({
  collapsed: Persistence.record(Persistence.fallback(Schema.Boolean, () => false)),
})

export const SettingsModels: Component<{
  active?: boolean
  directory?: string
  /** A provider to reveal, picked on the Providers page. */
  provider?: string
  /** The reveal of `provider` ended: it was shown, gave up, or the user moved on. */
  onConsumeTarget?: () => void
  headerAction?: JSX.Element
  onOpenProviders?: () => void
}> = (props) => {
  const dialog = useDialog()
  const language = useLanguage()
  const models = useModels()
  const server = useServer()
  const serverSdk = useServerSDK()
  const defaultModel = createDefaultModelController()
  const defaultModelSelection = createTitleModelSelection(models, defaultModel)
  const titleModel = createTitleModelController()
  const titleModelSelection = createTitleModelSelection(models, titleModel)

  const [doctorReports, setDoctorReports] = createSignal<Record<string, ModelDoctorReport>>({})
  const [doctorRunning, setDoctorRunning] = createSignal<Record<string, boolean>>({})

  onMount(() => {
    void serverSdk.api.model.doctor
      .list()
      .then((res) => {
        const next: Record<string, ModelDoctorReport> = {}
        for (const rep of res?.data ?? []) {
          next[rep.model] = rep
        }
        setDoctorReports(next)
      })
      .catch(() => {})
  })

  const runDoctor = async (modelRef: string) => {
    if (doctorRunning()[modelRef]) return
    setDoctorRunning((prev) => ({ ...prev, [modelRef]: true }))
    try {
      const report = await serverSdk.api.model.doctor.run({ model: modelRef })
      if (report) {
        setDoctorReports((prev) => ({ ...prev, [modelRef]: report }))
        const total = report.checks.filter((c) => !c.skipped).length || report.checks.length
        const passed = report.checks.filter((c) => c.ok).length
        showToast({
          variant: report.allOK ? "success" : "default",
          title: language.t(report.allOK ? "settings.models.doctor.passed" : "settings.models.doctor.partial", {
            passed,
            total,
          }),
        })
      }
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setDoctorRunning((prev) => ({ ...prev, [modelRef]: false }))
    }
  }

  const availableFallbackOptions = createMemo<FallbackModelOption[]>(() =>
    models.listed().map((item) => ({
      id: item.id,
      name: item.name,
      providerName: item.provider.name,
    })),
  )

  const parsedDefaultModel = createMemo(() => parseTitleModelRef(defaultModel.current()))

  const selectedDefaultModel = createMemo(() => {
    const ref = parsedDefaultModel()

    if (!ref) return undefined
    return (
      models.find({ providerID: ref.providerID, modelID: ref.modelID }) ??
      models.find({ providerID: ref.providerID, modelID: `${ref.providerID}/${ref.modelID}` })
    )
  })

  const defaultModelLabel = createMemo(() => {
    const raw = defaultModel.current()

    if (!raw) return language.t("settings.models.defaultModel.automatic")
    const item = selectedDefaultModel()

    return item ? item.name : raw
  })

  const parsedTitleModel = createMemo(() => parseTitleModelRef(titleModel.current()))

  const selectedTitleModel = createMemo(() => {
    const ref = parsedTitleModel()

    if (!ref) return undefined
    return (
      models.find({ providerID: ref.providerID, modelID: ref.modelID }) ??
      models.find({ providerID: ref.providerID, modelID: `${ref.providerID}/${ref.modelID}` })
    )
  })

  const titleModelLabel = createMemo(() => {
    const raw = titleModel.current()

    if (!raw) return language.t("settings.models.titleModel.automatic")
    const item = selectedTitleModel()

    return item ? item.name : raw
  })

  const openLeaderboard = () => {
    void dialog.show(() => (
      <SettingsServerDataScope server={server.conn} directory={props.directory}>
        <LocationProvider directory={props.directory ?? ""}>
          <DialogModelLeaderboard />
        </LocationProvider>
      </SettingsServerDataScope>
    ))
  }

  const openDefaultModelPicker = () => {
    void dialog.show(() => (
      <SettingsServerDataScope server={server.conn} directory={props.directory}>
        <LocationProvider directory={props.directory ?? ""}>
          <DialogSelectModel model={defaultModelSelection} />
        </LocationProvider>
      </SettingsServerDataScope>
    ))
  }

  const openTitleModelPicker = () => {
    void dialog.show(() => (
      <SettingsServerDataScope server={server.conn} directory={props.directory}>
        <LocationProvider directory={props.directory ?? ""}>
          <DialogSelectModel model={titleModelSelection} />
        </LocationProvider>
      </SettingsServerDataScope>
    ))
  }

  const [store, setStore] = persisted(
    Persist.serverGlobal(serverSdk.scope, "settings-v2.models.providers"),
    ModelProvidersSchema,
    { collapsed: {} },
  )

  const sections = new Map<string, HTMLElement>()

  const [sortByIntel, setSortByIntel] = createSignal(false)
  const [planEligibleOnly, setPlanEligibleOnly] = createSignal(false)

  const hasPlanMetadata = createMemo(() => models.listed().some((item) => item.plan !== undefined))
  const visibleIneligibleModels = createMemo(() =>
    models
      .list()
      .filter((item) => item.plan?.eligible === false && models.visible({ providerID: item.provider.id, modelID: item.id })),
  )
  const hideIneligibleFromPicker = () => {
    const targetsToHide = visibleIneligibleModels()
    if (targetsToHide.length === 0) return
    batch(() => {
      targetsToHide.forEach((item) =>
        models.setVisibility({ providerID: item.provider.id, modelID: item.id }, false),
      )
    })
    showToast({
      variant: "success",
      title: language.t("settings.models.filter.hideIneligibleDone", { count: targetsToHide.length }),
    })
  }

  const compareModels = (a: ModelItem, b: ModelItem, byIntel: boolean) => {
    if (byIntel) {
      const aIneligible = a.plan?.eligible === false ? 1 : 0
      const bIneligible = b.plan?.eligible === false ? 1 : 0
      if (aIneligible !== bIneligible) return aIneligible - bIneligible
      const aScore = a.benchmark?.intelligence ?? -1
      const bScore = b.benchmark?.intelligence ?? -1
      if (aScore !== bScore) return bScore - aScore
    }
    return a.name.localeCompare(b.name)
  }

  const filteredItems = createMemo(() => {
    const byIntel = sortByIntel()
    const eligibleOnly = planEligibleOnly()
    const base = eligibleOnly ? models.listed().filter((item) => item.plan?.eligible !== false) : models.listed()
    // Always return a newly sorted array reference so createMemo equality never suppresses useFilteredList reloads.
    return base.toSorted((a, b) => compareModels(a, b, byIntel))
  })

  const list = useFilteredList<ModelItem>({
    items: (_filter) => filteredItems(),
    key: (x) => `${x.provider.id}:${x.id}`,
    filterKeys: ["provider.name", "name", "id"],
    sortBy: (a, b) => compareModels(a, b, sortByIntel()),
    groupBy: (x) => x.provider.id,
    sortGroupsBy: (a, b) => {
      const aIndex = popularProviders.indexOf(a.category)
      const bIndex = popularProviders.indexOf(b.category)
      const aPopular = aIndex >= 0
      const bPopular = bIndex >= 0

      if (aPopular && !bPopular) return -1

      if (!aPopular && bPopular) return 1

      if (aPopular && bPopular) return aIndex - bIndex

      const aName = a.items[0].provider.name
      const bName = b.items[0].provider.name

      return aName.localeCompare(bName)
    },
  })

  const managed = createMemo(() => consoleModelGroup(models.listed()))
  const searching = () => list.filter().length > 0
  const expanded = (key: string) => searching() || !store.collapsed[key]

  const targets = (providerID: string, free: boolean) => visibilityTargets(models.list(), providerID, free, isFreeModel)
  const setProviderVisibility = (providerID: string, visible: boolean, free: boolean) =>
    batch(() => targets(providerID, free).forEach((item) =>
      models.setVisibility({ providerID: item.provider.id, modelID: item.id }, visible)))

  function ModelRows(props: { items: ModelItem[] }) {
    return (
      <SettingsList variant="catalog">
        <For each={props.items}>
          {(item) => {
            const key = { providerID: item.provider.id, modelID: item.id }
            const report = () => doctorReports()[item.id]
            const testing = () => Boolean(doctorRunning()[item.id])
            const summary = createMemo(() => {
              const rep = report()
              if (!rep) return undefined
              const checks = rep.checks ?? []
              const active = checks.filter((c) => !c.skipped)
              const total = active.length || checks.length
              const passed = active.filter((c) => c.ok).length
              const streamCheck = checks.find((c) => c.name === "streaming")
              const ttft = streamCheck && (streamCheck.firstTokenMS ?? 0) > 0 ? ` · ${streamCheck.firstTokenMS}ms` : ""
              const tooltip = checks
                .map((c) => `${c.ok ? "✓" : c.skipped ? "–" : "✗"} ${c.name}: ${c.detail}`)
                .join("\n")
              return { allOK: rep.allOK, text: `${rep.allOK ? "✓" : "✗"} ${passed}/${total}${ttft}`, tooltip }
            })

            return (
              <SettingsRow
                title={
                  <span class="inline-flex min-w-0 items-center gap-2">
                    <IntelligenceMeter
                      score={item.benchmark?.intelligence}
                      modelKey={`${item.provider.id}:${item.id}`}
                      modelName={item.name}
                      calibratable
                    />
                    <span
                      class="min-w-0 truncate"
                      classList={{ "opacity-60": item.plan?.eligible === false }}
                    >
                      {item.name}
                    </span>
                  </span>
                }
                description={item.benchmark?.summary ?? ""}
              >
                <div class="settings-model-controls">
                  <Show when={item.plan}>
                    {(plan) => (
                      <span
                        class="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 font-mono text-11-medium"
                        classList={{
                          "bg-v2-overlay-simple-overlay-hover text-v2-state-fg-success": plan().eligible && plan().free,
                          "bg-v2-overlay-simple-overlay-hover text-v2-text-text-muted": plan().eligible && !plan().free,
                          "bg-v2-state-bg-danger text-v2-state-fg-danger": !plan().eligible,
                        }}
                        title={
                          plan().eligible
                            ? plan().monthlyCredits
                              ? language.t("model.plan.includedCredits", {
                                  plan: plan().plan,
                                  credits: plan().monthlyCredits!,
                                })
                              : language.t("model.plan.included", { plan: plan().plan })
                            : language.t("model.plan.notIncluded", { plan: plan().plan })
                        }
                        data-testid="model-plan-badge"
                      >
                        {plan().free
                          ? language.t("model.plan.free")
                          : plan().eligible
                            ? plan().monthlyCredits
                              ? language.t("model.plan.credits", {
                                  plan: plan().plan,
                                  credits: plan().monthlyCredits!,
                                })
                              : plan().plan
                            : language.t("model.plan.ineligible")}
                      </span>
                    )}
                  </Show>
                  <div class="inline-flex shrink-0 items-center gap-1 text-v2-icon-icon-muted" data-testid="model-capability-icons">
                    <Show when={item.capabilities?.input?.image}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.details.input.image")}
                        aria-label={language.t("model.details.input.image")}
                      >
                        <Icon name="outline-photo" size="small" />
                      </span>
                    </Show>
                    <Show when={item.capabilities?.input?.pdf}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.details.input.pdf")}
                        aria-label={language.t("model.details.input.pdf")}
                      >
                        <Icon name="file-document" size="small" />
                      </span>
                    </Show>
                    <Show when={item.capabilities?.input?.audio}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.details.input.audio")}
                        aria-label={language.t("model.details.input.audio")}
                      >
                        <Icon name="outline-audio" size="small" />
                      </span>
                    </Show>
                    <Show when={item.capabilities?.input?.video}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.details.input.video")}
                        aria-label={language.t("model.details.input.video")}
                      >
                        <Icon name="outline-video" size="small" />
                      </span>
                    </Show>
                    <Show when={item.capabilities?.reasoning}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.tooltip.reasoning.allowed")}
                        aria-label={language.t("model.tooltip.reasoning.allowed")}
                      >
                        <Icon name="outline-brain" size="small" />
                      </span>
                    </Show>
                    <Show when={item.capabilities?.toolcall}>
                      <span
                        class="inline-flex items-center"
                        title={language.t("model.details.tools")}
                        aria-label={language.t("model.details.tools")}
                      >
                        <Icon name="terminal" size="small" />
                      </span>
                    </Show>
                  </div>
                  <Show when={item.limit?.context > 0}>
                    <span
                      class="inline-flex shrink-0 items-center rounded bg-v2-overlay-simple-overlay-hover px-1.5 py-0.5 font-mono text-11-medium text-v2-text-text-muted"
                      title={
                        item.limit.output > 0
                          ? `${language.t(
                              item.limit.estimated
                                ? "settings.models.context.estimatedTooltip"
                                : "settings.models.context.exactTooltip",
                              { tokens: item.limit.context.toLocaleString(language.intl()) },
                            )} · ${language.t("model.tooltip.output.label")}: ${item.limit.output.toLocaleString(language.intl())}`
                          : language.t(
                              item.limit.estimated
                                ? "settings.models.context.estimatedTooltip"
                                : "settings.models.context.exactTooltip",
                              { tokens: item.limit.context.toLocaleString(language.intl()) },
                            )
                      }
                      data-testid="model-context-badge"
                    >
                      {item.limit.estimated ? "~" : ""}
                      {formatContextCompact(item.limit.context)}
                    </span>
                  </Show>
                  <Show when={summary()}>
                    {(badge) => (
                      <span
                        class="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 font-mono text-11-medium"
                        classList={{
                          "bg-v2-overlay-simple-overlay-hover text-v2-state-fg-success": badge().allOK,
                          "bg-v2-state-bg-danger text-v2-state-fg-danger": !badge().allOK,
                        }}
                        title={badge().tooltip}
                        data-testid="model-doctor-badge"
                      >
                        {badge().text}
                      </span>
                    )}
                  </Show>
                  <Button
                    size="small"
                    variant="ghost-muted"
                    data-action="settings-model-doctor"
                    disabled={testing()}
                    onClick={() => void runDoctor(item.id)}
                  >
                    <Show when={testing()} fallback={<Icon name="check-small" size="small" />}>
                      <Loader />
                    </Show>
                    {language.t(testing() ? "settings.models.doctor.running" : "settings.models.doctor.run")}
                  </Button>
                  {/* The switch only hides the model from the picker. Editing its own
                      settings — the context window above all — is this control, so a
                      click on the row never means two different things. */}
                  <Button
                    size="small"
                    variant="ghost-muted"
                    aria-label={language.t("settings.models.params.edit")}
                    onClick={() =>
                      void dialog.show(() => (
                        <DialogModelParams
                          // `item.id` is already the contract's "<providerID>/<modelID>".
                          model={item.id}
                          name={item.name}
                          provider={item.provider.name}
                          availableModels={availableFallbackOptions()}
                          initialDoctor={report()}
                          onDoctorUpdate={(rep) =>
                            setDoctorReports((prev) => ({ ...prev, [item.id]: rep }))
                          }
                        />
                      ))
                    }
                  >
                    <Icon name="edit" />
                    {language.t("settings.models.parameters")}
                  </Button>
                  <div data-model-paint-key={modelPaintKey(key)}>
                    <Switch
                      hideLabel
                      checked={models.visible(key)}
                      onChange={(checked) => models.setVisibility(key, checked)}
                      aria-label={`${item.name} · ${language.t("settings.models.visibleInPicker")}`}
                    >
                      {language.t("settings.models.visibleInPicker")}
                    </Switch>
                  </div>
                </div>
              </SettingsRow>
            )
          }}
        </For>
      </SettingsList>
    )
  }

  const paint = createModelPaint({
    visible: models.visible,
    setVisibility: models.setVisibility,
  })

  const [reveal, setReveal] = createSignal(createModelsRevealState())
  let revealTimer: ReturnType<typeof setTimeout> | undefined
  let revealFrame: number | undefined

  const dispatch = (event: ModelsRevealEvent): void =>
    untrack(() => {
      const result = transitionModelsReveal(reveal(), event)
      setReveal(result.state)
      result.effects.forEach((effect) => {
        if (effect.type === "filter.clear") return list.clear()

        // Expand only the path to the target so the saved layout of other providers is kept.
        if (effect.type === "section.expand") {
          if (effect.expandConsole) setStore("collapsed", CONSOLE_GROUP_KEY, false)
          setStore("collapsed", effect.provider, false)

          return
        }

        if (effect.type === "timeout.start") {
          revealTimer = setTimeout(
            () => dispatch({ type: "reveal.timed-out", attempt: effect.attempt }),
            effect.timeoutMs,
          )

          return
        }

        if (effect.type === "timeout.cancel") {
          clearTimeout(revealTimer)
          revealTimer = undefined

          return
        }

        if (effect.type === "frame.cancel") {
          if (revealFrame !== undefined) cancelAnimationFrame(revealFrame)
          revealFrame = undefined

          return
        }

        if (effect.type === "target.consume") return props.onConsumeTarget?.()

        revealFrame = requestAnimationFrame(() => {
          revealFrame = undefined
          scrollToSection(sections.get(effect.provider))
          dispatch({ type: "frame.completed", attempt: effect.attempt })
        })
      })
    })

  createEffect(() =>
    dispatch({
      type: "target.synced",
      active: !!props.active,
      provider: props.provider,
      hasFilter: untrack(() => !!list.filter()),
    }),
  )

  // Checks the catalog only while a reveal looks for its provider.
  createEffect(() => {
    const provider = revealingModelProvider(reveal())

    if (!provider) return

    dispatch({
      type: "catalog.synced",
      hasFilter: !!list.filter(),
      inCatalog: list.grouped.latest.some((group) => group.category === provider),
      inConsoleGroup: !!managed()?.providers.some((item) => item.id === provider),
      sectionReady: !!sections.get(provider)?.isConnected,
    })
  })

  onCleanup(() => dispatch({ type: "disposed" }))

  return (
    <>
      <div class="settings-tab-header settings-tab-header--stacked">
        <div class="settings-tab-header-row">
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="settings-tab-title">{language.t("settings.models.title")}</h2>
            <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.models.description")}</p>
          </div>
          <div class="settings-tab-header-actions">{props.headerAction}</div>
        </div>
        <SettingsSearchField
          value={list.filter()}
          active={props.active ?? true}
          onInput={(value) => {
            dispatch({ type: "filter.typed" })
            list.onInput(value)
          }}
          placeholder={language.t("dialog.model.search.placeholder")}
        />
        <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              size="small"
              variant={sortByIntel() ? "contrast" : "ghost-muted"}
              onClick={() => setSortByIntel((prev) => !prev)}
            >
              <Icon name="sort" size="small" />
              {language.t(sortByIntel() ? "settings.models.sort.intelligence" : "settings.models.sort.name")}
            </Button>
            <Button size="small" variant="ghost-muted" onClick={openLeaderboard}>
              <Icon name="outline-brain" size="small" />
              {language.t("model.leaderboard.open")}
            </Button>
            <Show when={hasPlanMetadata()}>
              <Button
                size="small"
                variant={planEligibleOnly() ? "contrast" : "ghost-muted"}
                onClick={() => setPlanEligibleOnly((prev) => !prev)}
              >
                <Icon name="check-small" size="small" />
                {language.t("settings.models.filter.planEligibleOnly")}
              </Button>
            </Show>
            <Show when={visibleIneligibleModels().length > 0}>
              <Button size="small" variant="ghost-muted" onClick={hideIneligibleFromPicker}>
                {language.t("settings.models.filter.hideIneligible")} ({visibleIneligibleModels().length})
              </Button>
            </Show>
          </div>
          <BaselineChip />
        </div>
      </div>

      <div
        ref={paint.ref}
        class="settings-tab-body settings-models"
        data-model-paint={paint.painting() ? "painting" : ""}
      >
        <Show when={!searching()}>
          <ModelCatalogPanel />
        </Show>
        <Show
          when={!list.grouped.loading}
          fallback={
            <div class="settings-models-status">
              {language.t("common.loading")}
              {language.t("common.loading.ellipsis")}
            </div>
          }
        >
          <Show
            when={list.flat().length > 0}
            fallback={
              <Show
                when={list.filter()}
                fallback={<div class="settings-models-status">
                  <p>{language.t("dialog.model.empty")}</p>
                  <Show when={props.onOpenProviders}>
                    <Button variant="ghost-muted" onClick={props.onOpenProviders}>{language.t("settings.models.openProviders")}</Button>
                  </Show>
                </div>}
              >
                <div class="settings-tab-search-empty">
                  <SettingsSearchEmpty query={list.filter()} />
                  <Button variant="ghost-muted" onClick={() => list.clear()}>{language.t("settings.models.clearFilter")}</Button>
                </div>
              </Show>
            }
          >
            <ProviderModelSections
              groups={list.grouped.latest}
              managed={managed()}
              expanded={expanded}
              disabled={searching()}
              onExpandedChange={(key, value) => setStore("collapsed", key, !value)}
              onSetVisibility={setProviderVisibility}
              visibilityCount={(providerID, free) => targets(providerID, free).length}
              ref={(providerID, element) => {
                sections.set(providerID, element)
                // A ref runs before the section joins the document.
                queueMicrotask(() => {
                  if (element.isConnected) dispatch({ type: "section.ready", provider: providerID })
                })
              }}
              rows={(items) => <ModelRows items={items} />}
            />
          </Show>
        </Show>
        <section class="settings-section settings-models-preferences">
          <h3 class="settings-section-title">{language.t("settings.models.sessionDefaults")}</h3>
          <SettingsList>
            <SettingsRow
              title={language.t("settings.models.defaultModel.title")}
              description={language.t("settings.models.defaultModel.description")}
            >
              <div class="settings-models-title-control">
                <Show when={defaultModel.current()}>
                  <Button size="normal" variant="ghost-muted" onClick={() => defaultModel.select("")}>
                    {language.t("common.reset")}
                  </Button>
                </Show>
                <Button
                  data-action="settings-default-model"
                  size="normal"
                  variant="ghost-muted"
                  aria-label={language.t("settings.models.defaultModel.title")}
                  onClick={openDefaultModelPicker}
                >
                  <span class="flex min-w-0 items-center whitespace-nowrap leading-4">
                    <Show when={selectedDefaultModel()}>
                      {(item) => (
                        <>
                          <bdi class="min-w-0 shrink-[2] truncate text-v2-text-text-faint">{item().provider.name}</bdi>
                          <Slash />
                          <span class="sr-only">{" / "}</span>
                        </>
                      )}
                    </Show>
                    <bdi class="min-w-0 truncate">{defaultModelLabel()}</bdi>
                  </span>
                  <Show when={selectedDefaultModel() && parsedDefaultModel()?.variant}>
                    {(variant) => <span class="text-v2-text-text-faint capitalize">{variant()}</span>}
                  </Show>
                  <Icon name="chevron-down" />
                </Button>
              </div>
            </SettingsRow>
            <SettingsRow
              title={language.t("settings.models.titleModel.title")}
              description={language.t("settings.models.titleModel.description")}
            >
              <div class="settings-models-title-control">
                <Show when={titleModel.current()}>
                  <Button size="normal" variant="ghost-muted" onClick={() => titleModel.select("")}>
                    {language.t("common.reset")}
                  </Button>
                </Show>
                <Button
                  data-action="settings-title-model"
                  size="normal"
                  variant="ghost-muted"
                  aria-label={language.t("settings.models.titleModel.title")}
                  onClick={openTitleModelPicker}
                >
                  <span class="flex min-w-0 items-center whitespace-nowrap leading-4">
                    <Show when={selectedTitleModel()}>
                      {(item) => (
                        <>
                          <bdi class="min-w-0 shrink-[2] truncate text-v2-text-text-faint">{item().provider.name}</bdi>
                          <Slash />
                          <span class="sr-only">{" / "}</span>
                        </>
                      )}
                    </Show>
                    <bdi class="min-w-0 truncate">{titleModelLabel()}</bdi>
                  </span>
                  <Show when={selectedTitleModel() && parsedTitleModel()?.variant}>
                    {(variant) => <span class="text-v2-text-text-faint capitalize">{variant()}</span>}
                  </Show>
                  <Icon name="chevron-down" />
                </Button>
              </div>
            </SettingsRow>
          </SettingsList>
        </section>
      </div>
    </>
  )
}

function scrollToSection(section: HTMLElement | undefined) {
  if (!section?.isConnected) return
  const panel = section.closest<HTMLElement>(".settings-panel")
  const header = panel?.querySelector<HTMLElement>(".settings-tab-header")

  if (panel && header) {
    settingsScroller(panel).scrollBy({
      top: section.getBoundingClientRect().top - header.getBoundingClientRect().bottom - 24,
    })
  } else {
    section.scrollIntoView({ block: "start" })
  }

  section
    .querySelector<HTMLElement>(".provider-model-group-trigger, .settings-models-group-trigger")
    ?.focus({ preventScroll: true })
}
