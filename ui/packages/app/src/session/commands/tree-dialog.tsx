import { type Component, createMemo, For, Show } from "solid-js"
import { skipToken, useQuery } from "@tanstack/solid-query"
import { useParams } from "@solidjs/router"
import { useServerSDK } from "@/runtime/server/client"
import { showToast } from "@/shell/notifications/toast"
import { useDialog } from "@opencode/ui/context/dialog"
import { Dialog, DialogBody, DialogTitle, DialogTitleGroup } from "@opencode/ui/dialog"
import { useFilteredList } from "@opencode/ui/hooks"
import { Icon } from "@opencode/ui/icon"
import { Loader } from "@opencode/ui/loader"
import { MenuScroll } from "@opencode/ui/menu-scroll"
import { TextInput } from "@opencode/ui/text-input"
import { useLanguage } from "@/runtime/i18n/language"
import { createSessionTreeController } from "@/session/tree"
import type { SessionTreeTarget } from "@/session/tree-machine"
import "@/shell/commands/dialog.css"
import "@/shell/palette-menu.css"
import "@/shell/search-list.css"

interface TreeOption {
  id: string
  text: string
  time?: string
  target: SessionTreeTarget
}

function targetKey(target: SessionTreeTarget) {
  return target.type === "node" ? target.entryID : target.messageID
}

export const DialogTree: Component = () => {
  const params = useParams()
  const sdk = useServerSDK()
  const language = useLanguage()
  const tree = useQuery(() => {
    const sessionID = params.id
    return {
      queryKey: sessionID ? sdk.api.session.tree.get.queryKey({ sessionID }) : (["session.tree.get", "none"] as const),
      queryFn: sessionID
        ? async ({ signal }: { signal: AbortSignal }) => {
            try {
              return await sdk.api.session.tree.get({ sessionID }, { signal })
            } catch (err) {
              showToast({ title: language.t("common.requestFailed"), description: String(err) })
              return undefined
            }
          }
        : skipToken,
      retry: false,
      refetchOnMount: "always" as const,
    }
  })
  const dialog = useDialog()

  // A close from inside the dialog targets its own layer, and the controller stops once that layer starts closing.
  const controller = createSessionTreeController({
    surface: "dialog",
    closing: () => dialog.closing,
    onClose: () => dialog.close(),
  })

  const messages = createMemo((): TreeOption[] => {
    const value = tree.isPending ? undefined : tree.data
    if (!value) return []
    const current = value.leafID
    const byID = new Map(value.nodes.map((node) => [node.id, node]))
    let activeVisible = current
    while (activeVisible) {
      const node = byID.get(activeVisible)
      if (!node || node.kind !== "idle") break
      activeVisible = node.parentID ?? ""
    }
    const visible = value.nodes.filter((node) => node.kind !== "idle")
    const options = visible.toReversed().map((node): TreeOption => ({
      id: node.id, text: node.preview || `${node.kind} · ${node.id}`,
      time: node.id === activeVisible ? language.t("dialog.tree.current") : undefined,
      target: {type:"node", entryID:node.id, expectedLeaf:current},
    }))
    options.push({id:"root", text:language.t("dialog.tree.root"), time:current ? undefined : language.t("dialog.tree.current"), target:{type:"node", entryID:"", expectedLeaf:current}})
    return options
  })

  const handleSelect = (target: SessionTreeTarget) => {
    const sessionID = params.id

    if (sessionID) void controller.selectTarget({ sessionID, target })
  }

  return (
    <TreeDialog
      messages={messages()}
      disabled={controller.view().disabled}
      pending={controller.view().pending}
      onSelect={handleSelect}
    />
  )
}

export function TreeDialog(props: {
  messages: TreeOption[]
  disabled?: boolean
  pending?: SessionTreeTarget
  onSelect: (target: SessionTreeTarget) => void
}) {
  const language = useLanguage()

  const options = () => props.messages

  const pendingKey = () => (props.pending ? targetKey(props.pending) : undefined)

  const select = (item: TreeOption | undefined) => {
    if (item && !props.disabled) props.onSelect(item.target)
  }

  const list = useFilteredList({
    items: options,
    key: (x) => x.id,
    filterKeys: ["text"],
    onSelect: select,
  })

  let resultsRef: HTMLDivElement | undefined

  const onKeyDown = (event: KeyboardEvent) => {
    // While a selection runs the list holds still; Escape still reaches the dialog and cancels it.
    if (props.disabled) {
      if (event.key === "Enter" || event.key === "ArrowUp" || event.key === "ArrowDown") event.preventDefault()

      return
    }

    // The pointer leaving the rows clears the highlight, so Enter then selects the first match.
    if (event.key === "Enter" && !event.isComposing && !list.active()) {
      event.preventDefault()
      select(list.flat()[0])

      return
    }

    list.onKeyDown(event)
    const active = list.active()

    if (!active) return
    resultsRef?.querySelector(`[data-option-key="${CSS.escape(active)}"]`)?.scrollIntoView({ block: "nearest" })
  }

  return (
    <Dialog class="command-palette command-palette-compact history-picker" size="large" fit>
      <div class="sr-only">
        <DialogTitle>{language.t("command.session.tree")}</DialogTitle>
      </div>
      <DialogBody class="command-palette-body">
        <div class="palette-menu-search" data-slot="search-list-search">
          <TextInput
            type="search"
            appearance="base"
            class="!w-full"
            leadingIcon={<Icon name="magnifying-glass" />}
            value={list.filter()}
            readOnly={props.disabled}
            onInput={(event) => list.onInput(event.currentTarget.value)}
            onKeyDown={onKeyDown}
            placeholder={language.t("common.search.placeholder")}
            spellcheck={false}
            autocorrect="off"
            autocomplete="off"
            autocapitalize="off"
            autofocus
            aria-label={language.t("common.search.placeholder")}
            showClearButton={!props.disabled && !!list.filter()}
            clearIcon="close"
            clearLabel={language.t("common.clear")}
            onClearClick={() => list.clear()}
          />
        </div>
        <div class="history-picker-section">
          <DialogTitleGroup description={language.t("dialog.tree.description")} />
        </div>
        <MenuScroll class="min-h-0 flex-1" viewportClass="search-list-scroll" viewportRef={(el) => (resultsRef = el)}>
          <Show
            when={list.flat().length > 0}
            fallback={
              <div class="search-list-empty">
                {language.t(props.messages.length > 0 ? "dialog.tree.search.empty" : "dialog.tree.empty")}
              </div>
            }
          >
            <div role="listbox" class="search-list-results" data-slot="search-list-results">
              <For each={list.flat()}>
                {(item) => (
                  <button
                    type="button"
                    role="option"
                    aria-selected={list.active() === item.id}
                    aria-busy={pendingKey() === item.id || undefined}
                    disabled={props.disabled}
                    data-option-key={item.id}
                    data-active={list.active() === item.id ? "" : undefined}
                    data-slot="search-list-row"
                    class="search-list-row"
                    onMouseMove={() => !props.disabled && list.setActive(item.id)}
                    onMouseLeave={() => !props.disabled && list.setActive("")}
                    onMouseDown={(event) => event.preventDefault()}
                    onClick={() => select(item)}
                  >
                    <span class="search-list-row-text">
                      <span class="search-list-title" data-weight="regular" dir="auto">
                        {item.text}
                      </span>
                    </span>
                    <span class="search-list-trailing" dir="auto">
                      <Show when={pendingKey() === item.id} fallback={item.time}>
                        <Loader class="size-3 shrink-0" />
                      </Show>
                    </span>
                  </button>
                )}
              </For>
            </div>
          </Show>
        </MenuScroll>
      </DialogBody>
    </Dialog>
  )
}
