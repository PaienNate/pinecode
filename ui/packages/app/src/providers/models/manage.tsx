import { useSettingsDialog } from "@/settings/command"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { Icon } from "@opencode/ui/icon"
import { Switch } from "@opencode/ui/switch"
import { TextInput } from "@opencode/ui/text-input"
import { useFilteredList } from "@opencode/ui/hooks"
import { createMemo, createSignal, For, Show, type Component } from "solid-js"
import { createStore } from "solid-js/store"
import { useLocal } from "@/providers/models/selection"
import { isFreeModel } from "@/providers/models/models"
import { popularProviders } from "@/providers/catalog/providers"
import { useLanguage } from "@/runtime/i18n/language"
import { useDialog } from "@opencode/ui/context/dialog"
import { consoleModelGroup, ProviderModelSections } from "@/providers/models/provider-group"
import { BaselineChip, IntelligenceMeter } from "./intelligence-meter"
import { DialogModelLeaderboard } from "./leaderboard-dialog"
import { createModelPaint, modelPaintKey, type ModelPaintKey } from "./paint"
import "@/settings/settings.css"
import "@/shell/search-list.css"
import "./manage.css"

type ModelItem = ReturnType<ReturnType<typeof useLocal>["model"]["list"]>[number]

export const DialogManageModels: Component = () => {
  const local = useLocal()
  const language = useLanguage()
  const dialog = useDialog()
  const [store, setStore] = createStore<{ collapsed: Record<string, boolean> }>({ collapsed: {} })

  const handleConnectProvider = useSettingsDialog("providers")

  const setProviderVisibility = (providerID: string, checked: boolean, free: boolean) => {
    local.model
      .list()
      .filter((x) => x.provider.id === providerID && isFreeModel(x) === free)
      .forEach((x) => {
        local.model.setVisibility({ modelID: x.id, providerID: x.provider.id }, checked)
      })
  }

  const setModelVisibility = (item: ModelItem, checked: boolean) => {
    local.model.setVisibility({ modelID: item.id, providerID: item.provider.id }, checked)
  }

  const [sortByIntel, setSortByIntel] = createSignal(false)
  const [planEligibleOnly, setPlanEligibleOnly] = createSignal(false)

  const hasPlanMetadata = createMemo(() => local.model.list().some((item) => item.plan !== undefined))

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
    const base = eligibleOnly ? local.model.list().filter((item) => item.plan?.eligible !== false) : local.model.list()
    return base.toSorted((a, b) => compareModels(a, b, byIntel))
  })

  const list = useFilteredList<ModelItem>({
    items: () => filteredItems(),
    key: (x) => `${x.provider.id}:${x.id}`,
    filterKeys: ["provider.name", "name", "id"],
    sortBy: (a, b) => compareModels(a, b, sortByIntel()),
    groupBy: (x) => x.provider.id,
    sortGroupsBy: (a, b) => {
      const aRank = popularProviders.indexOf(a.category)
      const bRank = popularProviders.indexOf(b.category)
      const aPopular = aRank >= 0
      const bPopular = bRank >= 0

      if (aPopular && !bPopular) return -1

      if (!aPopular && bPopular) return 1

      if (aPopular && bPopular) return aRank - bRank

      return a.items[0].provider.name.localeCompare(b.items[0].provider.name)
    },
  })

  const managed = createMemo(() => consoleModelGroup(local.model.list()))
  const searching = () => list.filter().length > 0
  const expanded = (key: string) => searching() || !store.collapsed[key]

  const paint = createModelPaint({
    visible: (key: ModelPaintKey) => local.model.visible(key),
    setVisibility: (key: ModelPaintKey, visible: boolean) => local.model.setVisibility(key, visible),
  })

  function ModelRows(props: { items: ModelItem[] }) {
    const visible = (item: ModelItem) => local.model.visible({ modelID: item.id, providerID: item.provider.id })

    return (
      <div class="manage-models-rows">
        <For each={props.items}>
          {(item) => {
            const key = { providerID: item.provider.id, modelID: item.id }

            return (
              <div
                class="search-list-row"
                data-model-paint-key={modelPaintKey(key)}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => setModelVisibility(item, !visible(item))}
              >
                <div class="search-list-row-text flex items-center gap-2">
                  <IntelligenceMeter
                    score={item.benchmark?.intelligence}
                    modelKey={`${item.provider.id}:${item.id}`}
                    modelName={item.name}
                    calibratable
                    compact
                  />
                  <span class="search-list-title min-w-0 truncate" classList={{ "opacity-60": item.plan?.eligible === false }}>
                    {item.name}
                  </span>
                </div>
                <div class="search-list-trailing flex items-center gap-1.5" onClick={(event) => event.stopPropagation()}>
                  <Show when={item.plan}>
                    {(plan) => (
                      <span
                        class="inline-flex shrink-0 items-center rounded px-1.5 py-0.5 font-mono text-[11px] leading-none"
                        classList={{
                          "bg-v2-overlay-simple-overlay-hover text-v2-state-fg-success": plan().eligible && plan().free,
                          "bg-v2-overlay-simple-overlay-hover text-v2-text-text-muted": plan().eligible && !plan().free,
                          "bg-v2-state-bg-danger-subtle text-v2-state-fg-danger": !plan().eligible,
                        }}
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
                  <Switch checked={visible(item)} onChange={(checked) => setModelVisibility(item, checked)} hideLabel>
                    {item.name}
                  </Switch>
                </div>
              </div>
            )
          }}
        </For>
      </div>
    )
  }

  return (
    <Dialog size="large" variant="settings" class="settings-manage-models-dialog search-dialog">
      <DialogHeader hideClose={true} closeLabel={language.t("common.close")}>
        <DialogTitleGroup
          title={language.t("dialog.model.manage")}
          description={language.t("dialog.model.manage.description")}
        />
        <Button variant="neutral" size="small" icon="plus" class="-me-0.5" onClick={handleConnectProvider}>
          {language.t("command.provider.connect")}
        </Button>
      </DialogHeader>
      <DialogBody class="flex min-h-0 flex-1 flex-col">
        <div class="manage-models-search search-dialog-search flex flex-col gap-2">
          <TextInput
            type="search"
            appearance="base"
            class="!h-8 !w-full self-stretch"
            leadingIcon={<Icon name="magnifying-glass" />}
            value={list.filter()}
            onInput={(event) => list.onInput(event.currentTarget.value)}
            placeholder={language.t("common.search.placeholder")}
            spellcheck={false}
            autocorrect="off"
            autocomplete="off"
            autocapitalize="off"
            autofocus
            aria-label={language.t("dialog.model.search.placeholder")}
            showClearButton={!!list.filter()}
            clearIcon="close"
            clearLabel={language.t("common.clear")}
            onClearClick={() => list.clear()}
          />
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <Button
                size="small"
                variant={sortByIntel() ? "contrast" : "ghost-muted"}
                onClick={() => setSortByIntel((prev) => !prev)}
              >
                <Icon name="sort" size="small" />
                {language.t(sortByIntel() ? "settings.models.sort.intelligence" : "settings.models.sort.name")}
              </Button>
              <Button
                size="small"
                variant="ghost-muted"
                onClick={() => void dialog.push(() => <DialogModelLeaderboard />)}
              >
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
            </div>
            <BaselineChip />
          </div>
        </div>
        <div data-slot="manage-models-scroll" class="relative min-h-0 flex-1">
          <div
            ref={paint.ref}
            class="settings-panel settings-models"
            data-model-paint={paint.painting() ? "painting" : ""}
          >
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
                  <div class="settings-models-status">
                    <span>{language.t("dialog.model.empty")}</span>
                    <Show when={list.filter()}>
                      <span class="settings-models-status-filter">&quot;{list.filter()}&quot;</span>
                    </Show>
                  </div>
                }
              >
                <ProviderModelSections
                  groups={list.grouped.latest}
                  managed={managed()}
                  expanded={expanded}
                  disabled={searching()}
                  onExpandedChange={(key, value) => setStore("collapsed", key, !value)}
                  onSetVisibility={setProviderVisibility}
                  cards
                  rows={(items) => <ModelRows items={items} />}
                />
              </Show>
            </Show>
          </div>
        </div>
      </DialogBody>
    </Dialog>
  )
}
