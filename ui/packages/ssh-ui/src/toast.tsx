import { For, Show } from "solid-js"
import { Portal } from "solid-js/web"
import IconCheckCircle2 from "~icons/lucide/check-circle-2"
import IconInfo from "~icons/lucide/info"
import IconX from "~icons/lucide/x"
import IconXCircle from "~icons/lucide/x-circle"

export type SSHToastKind = "success" | "info" | "error"

export type SSHToastItem = {
  id: number
  kind: SSHToastKind
  text: string
}

type ToastHostProps = {
  items: SSHToastItem[]
  onDismiss: (id: number) => void
}

function toastStyle(kind: SSHToastKind): Record<string, string> {
  if (kind === "success") {
    return { "border-color": "var(--ssh-success-border)", color: "var(--ssh-success)" }
  }
  if (kind === "error") {
    return { "border-color": "var(--ssh-danger-border)", color: "var(--ssh-danger)" }
  }
  return { "border-color": "var(--ssh-info-border)", color: "var(--ssh-info)" }
}

export function SSHToastHost(props: ToastHostProps) {
  return (
    <Show when={props.items.length > 0}>
      <Portal>
        <div class="pointer-events-none fixed bottom-4 right-4 z-[90] flex max-w-sm flex-col gap-2">
          <For each={props.items}>
            {(item) => (
              <div
                role="status"
                class="pointer-events-auto flex items-center gap-2 rounded-lg border bg-v2-background-bg-base px-3 py-2 text-xs shadow-xl backdrop-blur-sm"
                style={toastStyle(item.kind)}
              >
                <Show when={item.kind === "success"}>
                  <IconCheckCircle2 class="size-3.5 shrink-0" />
                </Show>
                <Show when={item.kind === "info"}>
                  <IconInfo class="size-3.5 shrink-0" />
                </Show>
                <Show when={item.kind === "error"}>
                  <IconXCircle class="size-3.5 shrink-0" />
                </Show>
                <span class="min-w-0 flex-1 break-all text-v2-text-text-strong">{item.text}</span>
                <button
                  type="button"
                  class="shrink-0 rounded p-0.5 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
                  onClick={() => props.onDismiss(item.id)}
                >
                  <IconX class="size-3" />
                </button>
              </div>
            )}
          </For>
        </div>
      </Portal>
    </Show>
  )
}
