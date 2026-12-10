import type { McpServer, McpToolInfo, ModelInfo, ProviderInfo, SkillInfo, TeamInfo } from "@opencode/client/promise"
import { Popover } from "@kobalte/core/popover"
import { Button } from "@opencode/ui/button"
import { Checkbox } from "@opencode/ui/checkbox"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogTitleGroup } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { Field } from "@opencode/ui/field"
import { Icon } from "@opencode/ui/icon"
import { TextInput } from "@opencode/ui/text-input"
import { For, Show, createSignal, createUniqueId, onCleanup, onMount, untrack, type JSX } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
import { collectionValues, transitionCollection, type Collection } from "./collection"
import { createTeamCollection, TeamCollectionStatus } from "./collection-view"
import { showToast } from "@/shell/notifications/toast"
import {
  addMember,
  buildSaveTeam,
  hasPick,
  invertSelection,
  invertServers,
  parsePicks,
  removeMember,
  selectAll,
  selectAllServers,
  serverSelection,
  togglePick,
  toggleServer,
} from "./machine"

type Group = "leadership" | "staff"

type TeamDialogState = {
  draft: TeamInfo
  tools: Record<string, Collection<McpToolInfo>>
  expanded: Record<string, boolean>
  pending: string
  busy: boolean
}

function Group(props: { title: string; hint: string; form: JSX.Element; list: JSX.Element }) {
  return (
    <section
      class="flex min-w-0 flex-col gap-2.5 rounded-lg bg-v2-background-bg-base p-3.5"
      style={{ "box-shadow": "0 0 0 0.5px var(--v2-border-border-base)" }}
    >
      <div class="flex flex-col gap-0.5">
        <h3 class="m-0 text-13-medium text-v2-text-text-strong">{props.title}</h3>
        <p class="m-0 text-12-regular text-v2-text-text-muted">{props.hint}</p>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,250px)_minmax(0,1fr)]">
        <div class="flex min-w-0 flex-col gap-2">{props.form}</div>
        <div class="flex min-w-0 flex-col gap-1">{props.list}</div>
      </div>
    </section>
  )
}

export function DialogTeam(props: { team: TeamInfo; creating: boolean; directory?: string; onDone: () => void }) {
  const language = useLanguage()
  const sdk = useServerSDK()
  const dialog = useDialog()

  const initial = untrack(() => props.team)
  const [state, setState] = createStore<TeamDialogState>({
    draft: {
      name: initial.name,
      leadership: {
        members: initial.leadership.members.length
          ? initial.leadership.members.map((seat) => ({ ...seat }))
          : [{ model: "", net_tokens: 0 }],
        scope: { skills: initial.leadership.scope.skills, mcp: initial.leadership.scope.mcp },
      },
      staff: {
        members: initial.staff.members.map((seat) => ({ ...seat })),
        scope: { skills: initial.staff.scope.skills, mcp: initial.staff.scope.mcp },
      },
    },
    tools: {},
    expanded: {},
    pending: "",
    busy: false,
  })
  const [nameTouched, setNameTouched] = createSignal(false)
  const [attemptedSubmit, setAttemptedSubmit] = createSignal(false)

  const location = () => ({ directory: props.directory ?? "" })

  const models = createTeamCollection<ModelInfo>(async (signal) => (await sdk.api.model.list({ location: location() }, { signal })).data)
  const providers = createTeamCollection<ProviderInfo>(async (signal) => (await sdk.api.provider.list({ location: location() }, { signal })).data)
  const skillCatalog = createTeamCollection<SkillInfo>(async (signal) => (await sdk.api.skill.list({ location: location() }, { signal })).data)
  const serverCatalog = createTeamCollection<McpServer>(async (signal) => (await sdk.api.mcp.list({ location: location() }, { signal })).data)
  onMount(() => {
    void models.load()
    void providers.load()
    void skillCatalog.load()
    void serverCatalog.load()
  })
  const providerName = (id: string) => collectionValues(providers.state()).find((item) => item.id === id)?.name ?? id

  onCleanup(() => {
    for (const entry of Object.values(state.tools)) if (entry.type === "loading") entry.request.abort()
  })

  const loadTools = async (name: string) => {
    const current = state.tools[name] ?? { type: "idle" }
    if (current.type === "loading" || current.type === "ready") return
    const request = new AbortController()
    setState("tools", name, () => transitionCollection<McpToolInfo>(current, { type: "load", request }))
    try {
      const signal = AbortSignal.any([request.signal, AbortSignal.timeout(20_000)])
      const response = await sdk.api.mcp.server.get({ server: name, location: location() }, { signal })
      const values = readOne<{ tools?: McpToolInfo[] }>(response)?.tools ?? []
      setState("tools", name, (entry) => transitionCollection(entry, { type: "ready", request, values }))
    } catch {
      setState("tools", name, (entry) => transitionCollection(entry, { type: "failed", request }))
    }
  }

  const expand = (name: string) => {
    const open = !state.expanded[name]
    setState("expanded", name, open)
    if (open) void loadTools(name)
  }

  const findModel = (value: string) => {
    const hash = value.indexOf("#")
    const base = (hash === -1 ? value : value.slice(0, hash)).trim()
    const slash = base.indexOf("/")
    if (slash <= 0) return undefined
    const providerID = base.slice(0, slash)
    const bareModelID = base.slice(slash + 1)
    return collectionValues(models.state()).find(
      (item) => item.id === base || (item.providerID === providerID && item.modelID === bareModelID),
    )
  }

  const modelName = (value: string) => {
    if (!value.trim()) return language.t("settings.teams.pickModel")
    const model = findModel(value)
    const hash = value.indexOf("#")
    const variant = hash === -1 ? "" : value.slice(hash + 1).trim()
    return model ? `${model.name}${variant ? ` (${variant})` : ""} · ${providerName(model.providerID)}` : value
  }

  const windowLabel = (model?: ModelInfo) => {
    const limit = model?.limit
    if (!limit?.context) return language.t("settings.teams.windowAuto")
    return limit.estimated ? `${language.t("settings.teams.estimated")} ${limit.context}` : String(limit.context)
  }

  const modelFacts = (value: string) => {
    const found = findModel(value)
    if (!found) return undefined
    const window = windowLabel(found)
    const input = found.cost?.[0]?.input
    return { window, price: input === undefined ? "—" : `$${input}/M` }
  }

  const ModelDropdown = (row: { value: string; onPick: (key: string) => void }) => {
    const [open, setOpen] = createSignal(false)
    const [query, setQuery] = createSignal("")
    const list = () => {
      const needle = query().trim().toLowerCase()
      const all = collectionValues(models.state()).filter((item) => item.enabled)
      return needle
        ? all.filter((item) => `${item.name} ${providerName(item.providerID)} ${item.id}`.toLowerCase().includes(needle))
        : all
    }

    return (
      <Popover open={open()} onOpenChange={setOpen} placement="bottom-start" gutter={4}>
        <Popover.Trigger
          as="button"
          type="button"
          class="flex h-8 w-full items-center gap-2 rounded-md bg-v2-background-bg-base px-2.5 text-left text-13-regular hover:bg-v2-overlay-simple-overlay-hover"
          style={{ "box-shadow": "var(--v2-elevation-input)" }}
          aria-label={language.t("settings.teams.pickModel")}
        >
          <span class="min-w-0 flex-1 truncate" classList={{ "text-v2-text-text-faint": !row.value }}>
            {modelName(row.value)}
          </span>
          <Icon name={open() ? "chevron-up" : "chevron-down"} size="small" />
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            data-floating-overlay=""
            class="z-50 flex w-72 max-w-[calc(100vw-2rem)] flex-col gap-1.5 rounded-lg bg-v2-background-bg-base p-1.5"
            style={{ "box-shadow": "var(--v2-elevation-floating)" }}
          >
            <TextInput
              appearance="small"
              aria-label={language.t("settings.teams.searchModel")}
              placeholder={language.t("settings.teams.searchModel")}
              value={query()}
              onInput={(event) => setQuery(event.currentTarget.value)}
            />
            <TeamCollectionStatus type={models.state().type} retry={() => void models.load()} />
            <div class="flex max-h-64 flex-col overflow-y-auto" data-scrollable>
              <For each={list()}>
                {(item) => (
                  <button
                    type="button"
                    class="truncate rounded px-2 py-1.5 text-left text-13-regular hover:bg-v2-overlay-simple-overlay-hover"
                    onClick={() => {
                      row.onPick(`${item.providerID}/${item.modelID}`)
                      setOpen(false)
                      setQuery("")
                    }}
                  >
                    <span class="block truncate">{item.name}</span>
                    <span class="block truncate text-11-regular text-v2-text-text-muted" title={item.id}>
                      {providerName(item.providerID)} · {item.modelID}
                    </span>
                  </button>
                )}
              </For>
              <Show when={models.state().type === "ready" && list().length === 0}>
                <span class="px-2 py-1 text-11-regular text-v2-text-text-muted">{language.t("settings.teams.noModel")}</span>
              </Show>
            </div>
          </Popover.Content>
        </Popover.Portal>
      </Popover>
    )
  }

  /** 工具配置：宽敞浮层弹窗，避免在 250px 左栏内被挤压。 */
  const ToolsButton = (scope: { group: Group }) => {
    const [open, setOpen] = createSignal(false)
    const [tab, setTab] = createSignal<"skills" | "mcp">("skills")
    const [query, setQuery] = createSignal("")

    const skills = () => state.draft[scope.group].scope.skills
    const setSkills = (value: string[]) => setState("draft", scope.group, "scope", "skills", value)
    const mcp = () => state.draft[scope.group].scope.mcp
    const setMcp = (value: string[]) => setState("draft", scope.group, "scope", "mcp", value)

    const skillOptions = () =>
      collectionValues(skillCatalog.state())
        .filter((skill) => skill.enabled)
        .map((skill) => skill.name)
    const skillList = () => {
      const needle = query().trim().toLowerCase()
      const all = skillOptions()
      return needle ? all.filter((name) => name.toLowerCase().includes(needle)) : all
    }
    const toolsOf = (name: string) => collectionValues(state.tools[name]).map((tool) => tool.name)
    const servers = () => collectionValues(serverCatalog.state()).map((server) => server.name)

    const count = () => skills().length + parsePicks(mcp()).length
    const tabClass = (value: "skills" | "mcp") =>
      `rounded-md px-2.5 py-1 text-12-medium transition-colors ${
        tab() === value
          ? "bg-v2-background-bg-layer-02 text-v2-text-text-strong"
          : "text-v2-text-text-muted hover:text-v2-text-text-base"
      }`

    return (
      <Popover open={open()} onOpenChange={setOpen} placement="bottom-start" gutter={4}>
        <Popover.Trigger as={Button} size="small" variant="outline" class="w-full justify-between">
          <span>
            {language.t("settings.teams.tools")} ({count()})
          </span>
          <Icon name={open() ? "chevron-up" : "chevron-down"} size="small" />
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            data-floating-overlay=""
            class="z-50 flex w-[380px] max-w-[calc(100vw-2rem)] flex-col gap-2 rounded-lg bg-v2-background-bg-base p-2.5"
            style={{ "box-shadow": "var(--v2-elevation-floating)" }}
          >
            <div class="flex items-center gap-1 border-b border-v2-border-border-muted pb-2">
              <button type="button" class={tabClass("skills")} onClick={() => setTab("skills")}>
                {language.t("settings.teams.scope.skills")} ({skills().length})
              </button>
              <button type="button" class={tabClass("mcp")} onClick={() => setTab("mcp")}>
                {language.t("settings.teams.scope.mcp")} ({parsePicks(mcp()).length})
              </button>
            </div>

            <Show when={tab() === "skills"}>
              <TeamCollectionStatus type={skillCatalog.state().type} retry={() => void skillCatalog.load()} />
              <Show when={skillCatalog.state().type === "ready"}>
                <TextInput
                  appearance="small"
                  placeholder={language.t("settings.teams.searchSkill")}
                  value={query()}
                  onInput={(event) => setQuery(event.currentTarget.value)}
                />
                <Bulk
                  onAll={() => {
                    const visible = skillOptions()
                    const preserved = skills().filter((name) => !visible.includes(name))
                    setSkills([...preserved, ...selectAll(visible)])
                  }}
                  onInvert={() => {
                    const visible = skillOptions()
                    const preserved = skills().filter((name) => !visible.includes(name))
                    setSkills([...preserved, ...invertSelection(skills().filter((name) => visible.includes(name)), visible)])
                  }}
                  onClear={() => setSkills([])}
                />
                <div class="flex max-h-60 flex-col gap-0.5 overflow-y-auto" data-scrollable>
                  <For each={skillList()}>
                    {(name) => (
                      <div class="rounded px-1.5 py-1 hover:bg-v2-overlay-simple-overlay-hover">
                        <Checkbox
                          appearance="compact"
                          checked={skills().includes(name)}
                          onChange={() =>
                            setSkills(
                              skills().includes(name) ? skills().filter((value) => value !== name) : [...skills(), name],
                            )
                          }
                        >
                          <span class="truncate text-13-regular">{name}</span>
                        </Checkbox>
                      </div>
                    )}
                  </For>
                </div>
                <Show when={skillList().length === 0}>
                  <p class="m-0 py-1 text-12-regular text-v2-text-text-muted">{language.t("settings.teams.noSkills")}</p>
                </Show>
              </Show>
            </Show>

            <Show when={tab() === "mcp"}>
              <TeamCollectionStatus type={serverCatalog.state().type} retry={() => void serverCatalog.load()} />
              <Show when={serverCatalog.state().type === "ready"}>
                <Bulk
                  onAll={() => setMcp(selectAllServers(servers()))}
                  onInvert={() => setMcp(invertServers(mcp(), servers()))}
                  onClear={() => setMcp([])}
                />
                <Show
                  when={collectionValues(serverCatalog.state()).length > 0}
                  fallback={
                    <span class="px-1 py-1 text-12-regular text-v2-text-text-muted">
                      {language.t("settings.teams.scope.noServers")}
                    </span>
                  }
                >
                  <div class="flex max-h-60 flex-col gap-1 overflow-y-auto" data-scrollable>
                    <For each={collectionValues(serverCatalog.state())}>
                      {(entry) => {
                        const stateOf = () => serverSelection(mcp(), entry.name, toolsOf(entry.name))
                        return (
                          <div class="flex flex-col">
                            <div class="flex items-center gap-2 rounded px-1.5 py-1 hover:bg-v2-overlay-simple-overlay-hover">
                              <Checkbox
                                appearance="compact"
                                hideLabel
                                checked={stateOf() === "all"}
                                indeterminate={stateOf() === "partial"}
                                onChange={() => setMcp(toggleServer(mcp(), entry.name))}
                              >
                                {`${entry.name} ${language.t("settings.teams.scope.wholeServer")}`}
                              </Checkbox>
                              <button
                                type="button"
                                class="flex min-w-0 flex-1 items-center gap-1 text-left text-13-regular"
                                onClick={() => void expand(entry.name)}
                              >
                                <Icon name={state.expanded[entry.name] ? "chevron-down" : "chevron-right"} size="small" />
                                <span class="truncate">{entry.name}</span>
                              </button>
                            </div>
                            <Show when={state.expanded[entry.name]}>
                              <div class="ms-6 flex flex-col gap-1 py-1">
                                <TeamCollectionStatus
                                  type={state.tools[entry.name]?.type ?? "idle"}
                                  retry={() => void loadTools(entry.name)}
                                />
                                <Show when={state.tools[entry.name]?.type === "ready" && toolsOf(entry.name).length === 0}>
                                  <p class="m-0 text-12-regular text-v2-text-text-muted">{language.t("settings.teams.noTools")}</p>
                                </Show>
                                <For each={collectionValues(state.tools[entry.name])}>
                                  {(tool) => (
                                    <div class="rounded px-1 py-0.5 hover:bg-v2-overlay-simple-overlay-hover">
                                      <Checkbox
                                        appearance="compact"
                                        checked={hasPick(mcp(), entry.name, tool.name)}
                                        onChange={() => setMcp(togglePick(mcp(), { server: entry.name, tool: tool.name }))}
                                      >
                                        <span class="truncate font-mono text-12-regular">{tool.name}</span>
                                      </Checkbox>
                                    </div>
                                  )}
                                </For>
                              </div>
                            </Show>
                          </div>
                        )
                      }}
                    </For>
                  </div>
                </Show>
              </Show>
            </Show>
          </Popover.Content>
        </Popover.Portal>
      </Popover>
    )
  }

  const Bulk = (props: { onAll: () => void; onInvert: () => void; onClear: () => void }) => {
    const action = "rounded px-2 py-0.5 text-12-regular text-v2-text-text-accent hover:bg-v2-overlay-simple-overlay-hover"
    return (
      <div class="flex items-center gap-1">
        <button type="button" class={action} onClick={() => props.onAll()}>
          {language.t("settings.teams.selectAll")}
        </button>
        <button type="button" class={action} onClick={() => props.onInvert()}>
          {language.t("settings.teams.invert")}
        </button>
        <button type="button" class={action} onClick={() => props.onClear()}>
          {language.t("settings.teams.clear")}
        </button>
      </div>
    )
  }

  const invalidWindow = (n: number | undefined) => n !== undefined && (!Number.isSafeInteger(n) || n <= 0 || n > 2147483647)
  const invalidMemberTimeout = (n: number | undefined) => n !== undefined && (!Number.isSafeInteger(n) || n < 0 || n > 86400)
  const missingName = () => !state.draft.name.trim()
  const missingLead = () => !state.draft.leadership.members[0]?.model
  const invalidTimeout = () => state.draft.staff.members.some(({ timeout_seconds: n }) => invalidMemberTimeout(n))
  const invalid = () =>
    missingName() ||
    missingLead() ||
    state.draft.staff.members.some((member) => invalidWindow(member.context_window_override))
  const nameError = createUniqueId()
  const [confirmDelete, setConfirmDelete] = createSignal(false)

  const showNameError = () => missingName() && (nameTouched() || attemptedSubmit())
  const showLeadError = () => missingLead() && attemptedSubmit()

  const save = async () => {
    setAttemptedSubmit(true)
    const name = state.draft.name.trim()
    if (state.busy || invalid() || invalidTimeout() || confirmDelete()) return

    setState("busy", true)
    try {
      const saved = await sdk.api.team.save({ location: location(), team: buildSaveTeam(state.draft, name) })
      const warnings = saved?.warnings ?? []
      if (warnings.length > 0) {
        showToast({
          variant: "default",
          title: language.t("settings.teams.saved"),
          description: warnings.map((w) => `${w.field}: ${w.detail}`).join("; "),
        })
      } else {
        showToast({ variant: "success", title: language.t("settings.teams.saved") })
      }
      dialog.close()
      props.onDone()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setState("busy", false)
    }
  }

  const remove = async () => {
    if (state.busy || !confirmDelete()) return
    setState("busy", true)
    try {
      await sdk.api.team.delete({ name: state.draft.name })
      showToast({ variant: "success", title: language.t("settings.teams.deleted") })
      dialog.close()
      props.onDone()
    } catch (error) {
      showToast({
        variant: "error",
        title: language.t("common.requestFailed"),
        description: formatServerError(error, language.t),
      })
    } finally {
      setState("busy", false)
    }
  }

  return (
    <Dialog size="x-large" fit>
      <DialogHeader>
        <DialogTitleGroup title={language.t(props.creating ? "settings.teams.dialog.new" : "settings.teams.dialog.edit")} />
      </DialogHeader>
      <DialogBody class="min-h-0 flex-1 overflow-hidden px-3 pb-3">
        <div class="flex max-h-[65dvh] min-w-0 flex-col gap-3 overflow-y-auto px-1 pt-1" data-scrollable>
          <Field invalid={showNameError()}>
            <Field.Label>{language.t("settings.teams.name")}</Field.Label>
            <TextInput
              class="!w-full min-w-0"
              placeholder={language.t("settings.teams.namePlaceholder")}
              autocomplete="off"
              spellcheck={false}
              invalid={showNameError()}
              aria-describedby={showNameError() ? nameError : undefined}
              disabled={!props.creating}
              value={state.draft.name}
              onBlur={() => setNameTouched(true)}
              onInput={(event) => {
                setNameTouched(true)
                setState("draft", "name", event.currentTarget.value)
              }}
            />
            <Show when={showNameError()}>
              <span id={nameError} class="text-12-regular text-v2-state-fg-danger">
                {language.t("settings.teams.nameRequired")}
              </span>
            </Show>
          </Field>

          {Group({
            title: language.t("settings.teams.leadership"),
            hint: language.t("settings.teams.leadershipHint"),
            form: (
              <>
                <ModelDropdown
                  value={state.draft.leadership.members[0]?.model ?? ""}
                  onPick={(value) =>
                    setState("draft", "leadership", "members", 0, (prev) => ({
                      ...(prev ?? {}),
                      model: value,
                    }))
                  }
                />
                <Show when={showLeadError()}>
                  <p class="m-0 text-12-regular text-v2-state-fg-danger">{language.t("settings.teams.leadRequired")}</p>
                </Show>
                <Show when={modelFacts(state.draft.leadership.members[0]?.model ?? "")}>
                  {(facts) => (
                    <dl class="m-0 flex flex-col gap-0.5 px-1 text-11-regular text-v2-text-text-muted">
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.context")}</dt>
                        <dd class="m-0 font-mono">{facts().window}</dd>
                      </div>
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.price")}</dt>
                        <dd class="m-0 font-mono">{facts().price}</dd>
                      </div>
                    </dl>
                  )}
                </Show>
                {ToolsButton({ group: "leadership" })}
              </>
            ),
            list: (
              <Show
                when={state.draft.leadership.members[0]?.model}
                fallback={
                  <span class="px-1 py-2 text-12-regular text-v2-text-text-muted">
                    {language.t("settings.teams.leadership.empty")}
                  </span>
                }
              >
                <div class="flex items-center gap-2 rounded-md bg-v2-background-bg-layer-01 px-2.5 py-2 text-13-regular">
                  <Icon name="branch-out" size="small" class="shrink-0 text-v2-icon-icon-muted" />
                  <span class="min-w-0 flex-1 truncate">{modelName(state.draft.leadership.members[0].model)}</span>
                  <span class="shrink-0 text-11-regular text-v2-text-text-muted">
                    {language.t("settings.teams.lead.short")}
                  </span>
                </div>
              </Show>
            ),
          })}

          {Group({
            title: language.t("settings.teams.staff"),
            hint: language.t("settings.teams.staffHint"),
            form: (
              <>
                <ModelDropdown value={state.pending} onPick={(value) => setState("pending", value)} />
                <Show when={modelFacts(state.pending)}>
                  {(facts) => (
                    <dl class="m-0 flex flex-col gap-0.5 px-1 text-11-regular text-v2-text-text-muted">
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.context")}</dt>
                        <dd class="m-0 font-mono">{facts().window}</dd>
                      </div>
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.price")}</dt>
                        <dd class="m-0 font-mono">{facts().price}</dd>
                      </div>
                    </dl>
                  )}
                </Show>
                <Button
                  size="small"
                  variant="outline"
                  class="justify-center"
                  disabled={!state.pending || state.draft.staff.members.some((seat) => seat.model === state.pending)}
                  onClick={() => {
                    setState("draft", "staff", "members", (members) => addMember(members, state.pending))
                    setState("pending", "")
                  }}
                >
                  <Icon name="plus" size="small" />
                  {language.t("settings.teams.member.add")}
                </Button>
                {ToolsButton({ group: "staff" })}
              </>
            ),
            list: (
              <Show
                when={state.draft.staff.members.length > 0}
                fallback={
                  <span class="px-1 py-2 text-12-regular text-v2-text-text-muted">
                    {language.t("settings.teams.member.empty")}
                  </span>
                }
              >
                <For each={state.draft.staff.members}>
                  {(member, index) => (
                    <div class="flex min-w-0 flex-wrap items-center gap-2 border-b border-v2-border-border-muted px-1 py-2 text-13-regular last:border-b-0">
                      <span class="min-w-0 basis-full truncate text-13-medium sm:flex-1" title={modelName(member.model)}>
                        {modelName(member.model)}
                      </span>
                      <label class="flex shrink-0 items-center gap-1.5 text-11-regular text-v2-text-text-muted">
                        <span>{language.t("settings.teams.table.context")}</span>
                        <TextInput
                          appearance="small"
                          numeric
                          invalid={invalidWindow(member.context_window_override)}
                          type="number"
                          min="1"
                          max="2147483647"
                          step="1"
                          class="w-24"
                          aria-label={`${modelName(member.model)} · ${language.t("settings.teams.table.context")}`}
                          placeholder={windowLabel(findModel(member.model))}
                          value={member.context_window_override != null ? String(member.context_window_override) : ""}
                          onInput={(event) => {
                            const input = event.currentTarget
                            setState(
                              "draft",
                              "staff",
                              "members",
                              index(),
                              "context_window_override",
                              input.value === "" && !input.validity.badInput ? undefined : input.valueAsNumber,
                            )
                          }}
                        />
                      </label>
                      <label class="flex shrink-0 items-center gap-1.5 text-11-regular text-v2-text-text-muted">
                        <span>{language.t("settings.teams.timeout")}</span>
                        <TextInput
                          appearance="small"
                          numeric
                          invalid={invalidMemberTimeout(member.timeout_seconds)}
                          type="number"
                          min="0"
                          max="86400"
                          step="1"
                          class="w-20"
                          aria-label={`${modelName(member.model)} · ${language.t("settings.teams.timeout")}`}
                          placeholder={language.t("settings.teams.noTimeout")}
                          value={member.timeout_seconds != null ? String(member.timeout_seconds) : ""}
                          onInput={(event) => {
                            const input = event.currentTarget
                            setState(
                              "draft",
                              "staff",
                              "members",
                              index(),
                              "timeout_seconds",
                              input.value === "" && !input.validity.badInput ? undefined : input.valueAsNumber,
                            )
                          }}
                        />
                      </label>
                      <Button
                        size="small"
                        variant="ghost-danger"
                        aria-label={`${language.t("settings.teams.member.remove")} ${member.model}`}
                        onClick={() =>
                          setState("draft", "staff", "members", removeMember(state.draft.staff.members, index()))
                        }
                      >
                        {language.t("settings.teams.remove")}
                      </Button>
                      <Show when={invalidWindow(member.context_window_override)}>
                        <p class="m-0 basis-full text-12-regular text-v2-state-fg-danger">
                          {language.t("settings.teams.invalidWindow")}
                        </p>
                      </Show>
                      <Show when={invalidMemberTimeout(member.timeout_seconds)}>
                        <p class="m-0 basis-full text-12-regular text-v2-state-fg-danger">
                          {language.t("settings.teams.invalidTimeout")}
                        </p>
                      </Show>
                    </div>
                  )}
                </For>
              </Show>
            ),
          })}
        </div>
      </DialogBody>

      <Show when={confirmDelete()}>
        <div
          class="mx-4 mb-2 flex flex-wrap items-center gap-2 rounded-lg border-[0.5px] border-v2-state-border-danger bg-v2-state-bg-danger-subtle px-3 py-2"
          role="alert"
        >
          <p class="m-0 min-w-0 flex-1 break-all text-12-regular text-v2-state-fg-danger">
            {language.t("settings.teams.confirmDelete", { name: props.team.name })}
          </p>
          <Button size="small" variant="ghost-muted" disabled={state.busy} onClick={() => setConfirmDelete(false)}>
            {language.t("common.cancel")}
          </Button>
          <Button size="small" variant="danger" disabled={state.busy} onClick={() => void remove()}>
            {language.t("settings.teams.delete")}
          </Button>
        </div>
      </Show>
      <DialogFooter>
        <Show when={!props.creating}>
          <Button
            size="small"
            variant="ghost-danger"
            class="me-auto"
            onClick={() => setConfirmDelete(true)}
            disabled={state.busy || confirmDelete()}
          >
            {language.t("settings.teams.delete")}
          </Button>
        </Show>
        <Button variant="ghost-muted" size="small" onClick={() => dialog.close()} disabled={state.busy}>
          {language.t("settings.teams.cancel")}
        </Button>
        <Button
          variant="submit"
          size="small"
          onClick={() => void save()}
          disabled={state.busy || confirmDelete()}
        >
          {language.t("settings.teams.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

const readOne = <T,>(response: unknown): T | undefined => {
  const body = (response as { data?: unknown } | undefined)?.data ?? response
  return body as T | undefined
}
