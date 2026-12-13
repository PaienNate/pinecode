import { createEffect, createSignal, For, onCleanup, Show, type Component } from "solid-js"
import { Portal } from "solid-js/web"

export type ContextMenuEntry =
  | {
      kind: "item"
      label: string
      icon?: Component<{ class?: string }>
      danger?: boolean
      disabled?: boolean
      onSelect: () => void
    }
  | {
      kind: "separator"
    }

type ContextMenuProps = {
  x: number
  y: number
  items: ContextMenuEntry[]
  onClose: () => void
}

/**
 * Viewport-aware context menu rendered inside a <Portal> directly on
 * document.body so CSS `contain: content` / `transform` ancestors can never
 * offset its `position: fixed` pointer coordinates.
 */
export function ContextMenu(props: ContextMenuProps) {
  let menuRef: HTMLDivElement | undefined
  const [pos, setPos] = createSignal({ x: 0, y: 0 })

  createEffect(() => {
    const rawX = props.x
    const rawY = props.y
    setPos({ x: rawX, y: rawY })
    queueMicrotask(() => {
      if (!menuRef) return
      const rect = menuRef.getBoundingClientRect()
      const margin = 8
      let nextX = Math.round(rawX)
      let nextY = Math.round(rawY)
      if (nextX + rect.width > window.innerWidth - margin) {
        nextX = Math.max(margin, window.innerWidth - rect.width - margin)
      }
      if (nextY + rect.height > window.innerHeight - margin) {
        nextY = Math.max(margin, window.innerHeight - rect.height - margin)
      }
      setPos({ x: nextX, y: nextY })
    })
  })

  const onWindowMouseDown = (e: MouseEvent) => {
    if (menuRef && menuRef.contains(e.target as Node)) return
    props.onClose()
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape") props.onClose()
  }
  const onResize = () => props.onClose()

  window.addEventListener("mousedown", onWindowMouseDown)
  window.addEventListener("keydown", onKeyDown)
  window.addEventListener("resize", onResize)
  onCleanup(() => {
    window.removeEventListener("mousedown", onWindowMouseDown)
    window.removeEventListener("keydown", onKeyDown)
    window.removeEventListener("resize", onResize)
  })

  return (
    <Portal>
      <div
        ref={menuRef}
        role="menu"
        class="fixed z-[80] min-w-[180px] rounded-lg border border-border-weak-base bg-v2-background-bg-base py-1 shadow-xl select-none"
        style={{ left: `${pos().x}px`, top: `${pos().y}px` }}
        onContextMenu={(e) => e.preventDefault()}
      >
        <For each={props.items}>
          {(entry) => (
            <Show when={entry.kind === "item"} fallback={<div class="my-1 h-px bg-border-weak-base" />}>
              {(() => {
                const item = entry as Extract<ContextMenuEntry, { kind: "item" }>
                const Icon = item.icon
                return (
                  <button
                    type="button"
                    role="menuitem"
                    disabled={item.disabled}
                    class="flex w-full items-center gap-2.5 px-3 py-1.5 text-left text-xs transition-colors disabled:opacity-40 hover:bg-surface-base-hover"
                    style={item.danger ? { color: "var(--ssh-danger)" } : undefined}
                    classList={{
                      "text-v2-text-text-base hover:text-v2-text-text-strong": !item.danger,
                    }}
                    onClick={(e) => {
                      e.stopPropagation()
                      props.onClose()
                      item.onSelect()
                    }}
                  >
                    <Show when={Icon}>
                      {(Comp) => {
                        const C = Comp()
                        return <C class="size-3.5 shrink-0" />
                      }}
                    </Show>
                    <span class="truncate">{item.label}</span>
                  </button>
                )
              })()}
            </Show>
          )}
        </For>
      </div>
    </Portal>
  )
}
