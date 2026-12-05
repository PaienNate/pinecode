import type { McpServer, McpToolInfo, ModelInfo, SkillInfo, TeamInfo } from "@opencode/client/promise"
import { Popover } from "@kobalte/core/popover"
import { Button } from "@opencode/ui/button"
import { Dialog, DialogBody, DialogFooter, DialogHeader } from "@opencode/ui/dialog"
import { useDialog } from "@opencode/ui/context/dialog"
import { Icon } from "@opencode/ui/icon"
import { For, Show, createEffect, createSignal, onMount, type JSX } from "solid-js"
import { createStore } from "solid-js/store"
import { useLanguage } from "@/runtime/i18n/language"
import { useServerSDK } from "@/runtime/server/client"
import { formatServerError } from "@/runtime/server/errors"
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
  models: ModelInfo[]
  skills: SkillInfo[]
  servers: McpServer[]
  tools: Record<string, McpToolInfo[]>
  expanded: Record<string, boolean>
  /** The model chosen in the left column but not yet added to the list. */
  pending: string
  busy: boolean
}

/**
 * Group is one card split in two: the left column adds and configures, the right
 * column is the list that has already been added.
 *
 * That is the layout the wireframe asks for, and it is also what keeps the dialog
 * short: a form stacked above a list grows with every row, while a form beside a
 * list does not.
 */
function Group(props: { title: string; form: JSX.Element; list: JSX.Element }) {
  return (
    <section
      class="flex min-w-0 flex-col gap-2 rounded-lg bg-v2-background-bg-base p-3"
      style={{ "box-shadow": "0 0 0 0.5px var(--v2-border-border-base)" }}
    >
      <h4 class="text-[13px] font-[600] leading-5">{props.title}</h4>
      <div class="grid grid-cols-[minmax(0,260px)_minmax(0,1fr)] gap-3">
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

  const [state, setState] = createStore<TeamDialogState>({
    draft: {
      name: props.team.name,
      leadership: {
        members: props.team.leadership.members.length ? props.team.leadership.members.map((seat) => ({ ...seat })) : [{ model: "", net_tokens: 0 }],
        scope: { skills: props.team.leadership.scope.skills, mcp: props.team.leadership.scope.mcp },
      },
      staff: {
        members: props.team.staff.members.map((seat) => ({ ...seat })),
        scope: { skills: props.team.staff.scope.skills, mcp: props.team.staff.scope.mcp },
      },
    },
    models: [],
    skills: [],
    servers: [],
    tools: {},
    expanded: {},
    pending: "",
    busy: false,
  })

  const location = () => ({ directory: props.directory ?? "" })

  onMount(async () => {
    try {
      setState("servers", readList<McpServer>(await sdk.api.mcp.list({ location: location() })))
    } catch {
      setState("servers", [])
    }
    try {
      setState("models", readList<ModelInfo>(await sdk.api.model.list({ location: location() })))
    } catch {
      setState("models", [])
    }
    try {
      setState("skills", readList<SkillInfo>(await sdk.api.skill.list({ location: location() })))
    } catch {
      setState("skills", [])
    }
  })

  const expand = async (name: string) => {
    const open = !state.expanded[name]
    setState("expanded", name, open)
    if (!open || state.tools[name]) return
    try {
      const response = await sdk.api.mcp.server.get({ server: name, location: location() })
      setState("tools", name, readOne<{ tools?: McpToolInfo[] }>(response)?.tools ?? [])
    } catch {
      setState("tools", name, [])
    }
  }

  const findModel = (value: string) => {
    const slash = value.indexOf("/")
    if (slash <= 0) return undefined
    const providerID = value.slice(0, slash)
    const modelID = value.slice(slash + 1)
    return state.models.find((item) => item.providerID === providerID && item.modelID === modelID)
  }

  const modelName = (value: string) => {
    if (!value.trim()) return language.t("settings.teams.pickModel")
    return findModel(value)?.name ?? value
  }

  /** 上下文信息：这个模型能装多少、多少钱。 */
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
      const all = state.models.filter((item) => item.enabled)
      return (needle ? all.filter((item) => item.name.toLowerCase().includes(needle)) : all).slice(0, 80)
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
            class="z-50 flex w-72 flex-col gap-1 rounded-md bg-v2-background-bg-base p-1"
            style={{ "box-shadow": "var(--v2-elevation-floating)" }}
          >
            <input
              class="h-7 w-full rounded bg-v2-background-bg-layer-01 px-2 text-13-regular outline-none"
              placeholder={language.t("settings.teams.searchModel")}
              value={query()}
              onInput={(event) => setQuery(event.currentTarget.value)}
            />
            <div class="flex max-h-64 flex-col overflow-y-auto" data-scrollable>
              <For each={list()}>
                {(item) => (
                  <button
                    type="button"
                    class="truncate rounded px-2 py-1 text-left text-13-regular hover:bg-v2-overlay-simple-overlay-hover"
                    onClick={() => {
                      row.onPick(`${item.providerID}/${item.modelID}`)
                      setOpen(false)
                      setQuery("")
                    }}
                  >
                    {item.name}
                  </button>
                )}
              </For>
              <Show when={list().length === 0}>
                <span class="px-2 py-1 text-11-regular text-v2-text-text-muted">{language.t("settings.teams.noModel")}</span>
              </Show>
            </div>
          </Popover.Content>
        </Popover.Portal>
      </Popover>
    )
  }

  /** 工具配置：一个按钮打开的多选弹窗，技能与 MCP 都在里面。 */
  const ToolsButton = (scope: { group: Group }) => {
    const [open, setOpen] = createSignal(false)
    const [tab, setTab] = createSignal<"skills" | "mcp">("skills")
    const [query, setQuery] = createSignal("")

    const skills = () => state.draft[scope.group].scope.skills
    const setSkills = (value: string[]) => setState("draft", scope.group, "scope", "skills", value)
    const mcp = () => state.draft[scope.group].scope.mcp
    const setMcp = (value: string[]) => setState("draft", scope.group, "scope", "mcp", value)

    const skillOptions = () => state.skills.filter((skill) => skill.enabled).map((skill) => skill.name)
    const skillList = () => {
      const needle = query().trim().toLowerCase()
      const all = skillOptions()
      return needle ? all.filter((name) => name.toLowerCase().includes(needle)) : all
    }
    const toolsOf = (name: string) => (state.tools[name] ?? []).map((tool) => tool.name)
    const servers = () => state.servers.map((server) => server.name)

    const count = () => skills().length + parsePicks(mcp()).length
    const tabClass = (value: "skills" | "mcp") =>
      `rounded px-2 py-0.5 text-12-regular ${tab() === value ? "bg-v2-background-bg-layer-02 text-v2-text-text-base" : "text-v2-text-text-muted"}`

    return (
      <Popover open={open()} onOpenChange={setOpen} placement="right-start" gutter={6}>
        <Popover.Trigger
          as="button"
          type="button"
          class="flex h-8 w-full items-center gap-2 rounded-md bg-v2-background-bg-base px-2.5 text-left text-13-regular hover:bg-v2-overlay-simple-overlay-hover"
          style={{ "box-shadow": "var(--v2-elevation-input)" }}
        >
          <span class="min-w-0 flex-1 truncate">{language.t("settings.teams.tools")}</span>
          <span class="shrink-0 text-11-regular text-v2-text-text-muted">{count()}</span>
          <Icon name="chevron-right" size="small" />
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            data-floating-overlay=""
            class="z-50 flex w-80 flex-col gap-1 rounded-md bg-v2-background-bg-base p-2"
            style={{ "box-shadow": "var(--v2-elevation-floating)" }}
          >
            <div class="flex items-center gap-1 border-b border-v2-border-border-muted pb-1">
              <button type="button" class={tabClass("skills")} onClick={() => setTab("skills")}>
                {language.t("settings.teams.scope.skills")} ({skills().length})
              </button>
              <button type="button" class={tabClass("mcp")} onClick={() => setTab("mcp")}>
                {language.t("settings.teams.scope.mcp")} ({parsePicks(mcp()).length})
              </button>
            </div>

            <Show when={tab() === "skills"}>
              <input
                class="h-7 w-full rounded bg-v2-background-bg-layer-01 px-2 text-13-regular outline-none"
                placeholder={language.t("settings.teams.searchSkill")}
                value={query()}
                onInput={(event) => setQuery(event.currentTarget.value)}
              />
              <Bulk
                onAll={() => setSkills(selectAll(skillOptions()))}
                onInvert={() => setSkills(invertSelection(skills(), skillOptions()))}
                onClear={() => setSkills([])}
              />
              <div class="flex max-h-56 flex-col overflow-y-auto" data-scrollable>
                <For each={skillList()}>
                  {(name) => (
                    <label class="flex items-center gap-2 rounded px-1 py-1 text-13-regular hover:bg-v2-overlay-simple-overlay-hover">
                      <input
                        type="checkbox"
                        aria-label={name}
                        checked={skills().includes(name)}
                        onChange={() =>
                          setSkills(skills().includes(name) ? skills().filter((value) => value !== name) : [...skills(), name])
                        }
                      />
                      <span class="truncate">{name}</span>
                    </label>
                  )}
                </For>
              </div>
            </Show>

            <Show when={tab() === "mcp"}>
              <Bulk
                onAll={() => setMcp(selectAllServers(servers()))}
                onInvert={() => setMcp(invertServers(mcp(), servers()))}
                onClear={() => setMcp([])}
              />
              <Show
                when={state.servers.length > 0}
                fallback={<span class="px-1 py-1 text-11-regular text-v2-text-text-muted">{language.t("settings.teams.scope.noServers")}</span>}
              >
                <div class="flex max-h-56 flex-col overflow-y-auto" data-scrollable>
                  <For each={state.servers}>
                    {(entry) => {
                      const stateOf = () => serverSelection(mcp(), entry.name, toolsOf(entry.name))
                      let box: HTMLInputElement | undefined
                      createEffect(() => {
                        if (box) box.indeterminate = stateOf() === "partial"
                      })
                      return (
                        <div class="flex flex-col">
                          <div class="flex items-center gap-2 px-1">
                            <input
                              ref={box}
                              type="checkbox"
                              aria-label={`${entry.name} ${language.t("settings.teams.scope.wholeServer")}`}
                              checked={stateOf() !== "none"}
                              onChange={() => setMcp(toggleServer(mcp(), entry.name))}
                            />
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
                              <For each={state.tools[entry.name]}>
                                {(tool) => (
                                  <label class="flex items-center gap-2 text-13-regular">
                                    <input
                                      type="checkbox"
                                      aria-label={`${entry.name}/${tool.name}`}
                                      checked={hasPick(mcp(), entry.name, tool.name)}
                                      onChange={() => setMcp(togglePick(mcp(), { server: entry.name, tool: tool.name }))}
                                    />
                                    <span class="truncate font-mono text-12-regular">{tool.name}</span>
                                  </label>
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
          </Popover.Content>
        </Popover.Portal>
      </Popover>
    )
  }

  const Bulk = (props: { onAll: () => void; onInvert: () => void; onClear: () => void }) => {
    const action = "rounded px-2 py-0.5 text-12-regular text-v2-text-text-accent hover:bg-v2-overlay-simple-overlay-hover"
    return (
      <div class="flex items-center gap-1">
        <button type="button" class={action} onClick={props.onAll}>
          {language.t("settings.teams.selectAll")}
        </button>
        <button type="button" class={action} onClick={props.onInvert}>
          {language.t("settings.teams.invert")}
        </button>
        <button type="button" class={action} onClick={props.onClear}>
          {language.t("settings.teams.clear")}
        </button>
      </div>
    )
  }

  const invalidWindow = () => state.draft.staff.members.some(({ context_window_override: n }) =>
    n !== undefined && (!Number.isSafeInteger(n) || n <= 0 || n > 2147483647))

  const invalidTimeout = () => state.draft.staff.members.some(({ timeout_seconds: n }) =>
    n !== undefined && (!Number.isSafeInteger(n) || n < 0 || n > 86400))

  const save = async () => {
    const name = state.draft.name.trim()
    if (!name) {
      showToast({ variant: "error", title: language.t("settings.teams.nameRequired") })
      return
    }

    setState("busy", true)
    try {
      await sdk.api.team.save({ location: location(), team: buildSaveTeam(state.draft, name) })
      showToast({ variant: "success", title: language.t("settings.teams.saved") })
      dialog.close()
      props.onDone()
    } catch (error) {
      showToast({ variant: "error", title: language.t("common.requestFailed"), description: formatServerError(error, language.t) })
    } finally {
      setState("busy", false)
    }
  }

  const remove = async () => {
    setState("busy", true)
    try {
      await sdk.api.team.delete({ name: state.draft.name })
      showToast({ variant: "success", title: language.t("settings.teams.deleted") })
      dialog.close()
      props.onDone()
    } catch (error) {
      showToast({ variant: "error", title: language.t("common.requestFailed"), description: formatServerError(error, language.t) })
    } finally {
      setState("busy", false)
    }
  }

  return (
    <Dialog size="x-large" fit>
      <DialogHeader hideClose />
      <DialogBody class="min-h-0 flex-1 overflow-hidden px-3 pb-3">
        <div class="flex max-h-[76vh] flex-col gap-3 overflow-y-auto px-1 pt-1" data-scrollable>
          <h3 class="px-1 text-[13px] font-[600] leading-5">
            {language.t(props.creating ? "settings.teams.dialog.new" : "settings.teams.dialog.edit")}
          </h3>

          <label class="flex flex-col gap-1 px-1">
            <span class="text-[13px] leading-5">{language.t("settings.teams.name")}</span>
            <input
              class="w-full rounded-md border border-v2-border-border-base bg-v2-background-bg-base px-3 py-2 text-[13px] leading-5 outline-none focus:border-v2-border-border-focus"
              placeholder={language.t("settings.teams.namePlaceholder")}
              autocomplete="off"
              spellcheck="false"
              disabled={!props.creating}
              value={state.draft.name}
              onInput={(event) => setState("draft", "name", event.currentTarget.value)}
            />
          </label>

          {/* 领导班子：左边是该组的配置，右边是已经加了的东西。 */}
          {Group({
            title: language.t("settings.teams.leadership"),
            form: (
              <>
                <ModelDropdown value={state.draft.leadership.members[0]?.model ?? ""} onPick={(value) => setState("draft", "leadership", "members", 0, { model: value, context_window_override: undefined })} />
                <Show when={modelFacts(state.draft.leadership.members[0]?.model ?? "")}>
                  {(facts) => (
                    <dl class="flex flex-col gap-0.5 px-1 text-11-regular text-v2-text-text-muted">
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.context")}</dt>
                        <dd class="font-mono">{facts().window}</dd>
                      </div>
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.price")}</dt>
                        <dd class="font-mono">{facts().price}</dd>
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
                  <span class="px-1 py-2 text-11-regular text-v2-text-text-muted">
                    {language.t("settings.teams.leadership.empty")}
                  </span>
                }
              >
                <div class="flex items-center gap-2 rounded px-1 py-1 text-13-regular">
                  <Icon name="branch-out" size="small" />
                  <span class="min-w-0 flex-1 truncate">{modelName(state.draft.leadership.members[0]!.model)}</span>
                  <span class="shrink-0 text-11-regular text-v2-text-text-muted">
                    {language.t("settings.teams.lead.short")}
                  </span>
                </div>
              </Show>
            ),
          })}

          {/* 干部成员：左边选模型做添加，右边是已添加的列表（每行可删）。 */}
          {Group({
            title: language.t("settings.teams.staff"),
            form: (
              <>
                <ModelDropdown value={state.pending} onPick={(value) => setState("pending", value)} />
                <Show when={modelFacts(state.pending)}>
                  {(facts) => (
                    <dl class="flex flex-col gap-0.5 px-1 text-11-regular text-v2-text-text-muted">
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.context")}</dt>
                        <dd class="font-mono">{facts().window}</dd>
                      </div>
                      <div class="flex justify-between gap-2">
                        <dt>{language.t("settings.teams.table.price")}</dt>
                        <dd class="font-mono">{facts().price}</dd>
                      </div>
                    </dl>
                  )}
                </Show>
                <Button
                  size="small"
                  class="justify-center"
                  disabled={!state.pending || state.draft.staff.members.some((seat) => seat.model === state.pending)}
                  onClick={() => {
                    setState("draft", "staff", "members", (members) => addMember(members, state.pending))
                    setState("pending", "")
                  }}
                >
                  <Icon name="grid-plus" size="small" />
                  {language.t("settings.teams.member.add")}
                </Button>
                {ToolsButton({ group: "staff" })}
              </>
            ),
            list: (
              <>
                <Show
                  when={state.draft.staff.members.length > 0}
                  fallback={
                    <span class="px-1 py-2 text-11-regular text-v2-text-text-muted">
                      {language.t("settings.teams.member.empty")}
                    </span>
                  }
                >
                  <For each={state.draft.staff.members}>
                    {(member, index) => (
                      <div class="flex flex-wrap items-center gap-2 border-b border-v2-border-border-muted px-1 py-1 text-13-regular last:border-b-0">
                        <span class="min-w-0 flex-1 truncate">{modelName(member.model)}</span>
                        <label class="flex shrink-0 items-center gap-1 text-11-regular text-v2-text-text-muted">
                          {language.t("settings.teams.table.context")}
                          <input
                            type="number" min="1" max="2147483647" step="1"
                            class="h-7 w-24 rounded border border-v2-border-border-base px-1 text-12-regular"
                            aria-label={`${modelName(member.model)} · ${language.t("settings.teams.table.context")}`}
                            placeholder={windowLabel(findModel(member.model))}
                            value={member.context_window_override ?? ""}
                            onInput={(event) => {
                              const input = event.currentTarget
                              setState("draft", "staff", "members", index(), "context_window_override",
                                input.value === "" && !input.validity.badInput ? undefined : input.valueAsNumber)
                            }}
                          />
                        </label>
                        <label class="flex shrink-0 items-center gap-1 text-11-regular text-v2-text-text-muted">
                          {language.t("settings.teams.timeout")}
                          <input type="number" min="0" max="86400" step="1"
                            class="h-7 w-20 rounded border border-v2-border-border-base px-1 text-12-regular"
                            aria-label={`${modelName(member.model)} · ${language.t("settings.teams.timeout")}`}
                            placeholder={language.t("settings.teams.noTimeout")} value={member.timeout_seconds ?? ""}
                            onInput={(event) => {const input = event.currentTarget
                              setState("draft", "staff", "members", index(), "timeout_seconds",
                                input.value === "" && !input.validity.badInput ? undefined : input.valueAsNumber)
                            }} />
                        </label>
                        <button
                          type="button"
                          aria-label={`${language.t("settings.teams.member.remove")} ${member.model}`}
                          class="shrink-0 text-13-regular text-v2-state-fg-danger hover:underline"
                          onClick={() =>
                            setState("draft", "staff", "members", removeMember(state.draft.staff.members, index()))
                          }
                        >
                          {language.t("settings.teams.remove")}
                        </button>
                      </div>
                    )}
                  </For>
                </Show>
              </>
            ),
          })}
        </div>
      </DialogBody>

      <DialogFooter>
        <Show when={!props.creating}>
          <button
            type="button"
            class="me-auto text-[13px] leading-5 text-v2-state-fg-danger hover:underline"
            onClick={() => void remove()}
            disabled={state.busy}
          >
            {language.t("settings.teams.delete")}
          </button>
        </Show>
        <Button variant="ghost" size="small" onClick={() => dialog.close()} disabled={state.busy}>
          {language.t("settings.teams.cancel")}
        </Button>
        <Button size="small" onClick={() => void save()} disabled={state.busy || !state.draft.leadership.members[0]?.model || invalidWindow() || invalidTimeout()}>
          {language.t("settings.teams.save")}
        </Button>
      </DialogFooter>
    </Dialog>
  )
}

const readList = <T,>(response: unknown): T[] => {
  const body = (response as { data?: unknown } | undefined)?.data ?? response
  const list = (body as { data?: unknown } | undefined)?.data ?? body
  return Array.isArray(list) ? (list as T[]) : []
}

const readOne = <T,>(response: unknown): T | undefined => {
  const body = (response as { data?: unknown } | undefined)?.data ?? response
  return body as T | undefined
}
