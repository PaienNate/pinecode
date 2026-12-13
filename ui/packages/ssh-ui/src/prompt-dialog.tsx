import { createSignal, onMount, Show } from "solid-js"
import { Portal } from "solid-js/web"
import IconX from "~icons/lucide/x"

type PromptDialogProps = {
  title: string
  label: string
  initialValue?: string
  placeholder?: string
  confirmLabel: string
  cancelLabel: string
  onConfirm: (value: string) => void | Promise<void>
  onClose: () => void
}

/**
 * In-app modal rendered via <Portal> replacing window.prompt.
 */
export function PromptDialog(props: PromptDialogProps) {
  const [value, setValue] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  let inputRef: HTMLInputElement | undefined

  onMount(() => {
    setValue(props.initialValue ?? "")
    queueMicrotask(() => {
      inputRef?.focus()
      inputRef?.select()
    })
  })

  const handleSubmit = async (e: Event) => {
    e.preventDefault()
    const trimmed = value().trim()
    if (!trimmed) return
    setBusy(true)
    try {
      await props.onConfirm(trimmed)
      props.onClose()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Portal>
      <div
        class="fixed inset-0 z-[70] flex items-center justify-center p-4 backdrop-blur-[2px]"
        style={{ "background-color": "var(--ssh-backdrop)" }}
        onClick={(e) => {
          if (e.target === e.currentTarget && !busy()) props.onClose()
        }}
      >
        <form
          class="w-full max-w-sm overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl"
          onSubmit={(e) => void handleSubmit(e)}
        >
          <div class="flex items-center justify-between border-b border-border-weak-base px-4 py-2.5">
            <h3 class="text-sm font-semibold text-v2-text-text-strong">{props.title}</h3>
            <button
              type="button"
              class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
              onClick={() => props.onClose()}
            >
              <IconX class="size-4" />
            </button>
          </div>

          <div class="px-4 py-3">
            <label class="mb-1.5 block text-xs font-medium text-v2-text-text-muted">{props.label}</label>
            <input
              ref={inputRef}
              type="text"
              class="w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:border-border-strong-base focus:outline-none"
              value={value()}
              placeholder={props.placeholder}
              onInput={(e) => setValue(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") props.onClose()
              }}
            />
          </div>

          <div class="flex items-center justify-end gap-2 border-t border-border-weak-base px-4 py-2.5">
            <button
              type="button"
              class="rounded border border-border-weak-base px-3 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
              disabled={busy()}
              onClick={() => props.onClose()}
            >
              {props.cancelLabel}
            </button>
            <button
              type="submit"
              class="rounded px-3.5 py-1 text-xs font-medium hover:opacity-90 disabled:opacity-40"
              style={{
                "background-color": "var(--ssh-accent)",
                color: "var(--ssh-on-accent)",
              }}
              disabled={busy() || !value().trim()}
            >
              {props.confirmLabel}
            </button>
          </div>
        </form>
      </div>
    </Portal>
  )
}

type ConfirmDialogProps = {
  title: string
  message: string
  confirmLabel: string
  cancelLabel: string
  danger?: boolean
  onConfirm: () => void | Promise<void>
  onClose: () => void
}

/**
 * In-app modal rendered via <Portal> replacing window.confirm.
 */
export function ConfirmDialog(props: ConfirmDialogProps) {
  const [busy, setBusy] = createSignal(false)

  const handleConfirm = async () => {
    setBusy(true)
    try {
      await props.onConfirm()
      props.onClose()
    } finally {
      setBusy(false)
    }
  }

  return (
    <Portal>
      <div
        class="fixed inset-0 z-[70] flex items-center justify-center p-4 backdrop-blur-[2px]"
        style={{ "background-color": "var(--ssh-backdrop)" }}
        onClick={(e) => {
          if (e.target === e.currentTarget && !busy()) props.onClose()
        }}
      >
        <div class="w-full max-w-sm overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl">
          <div class="flex items-center justify-between border-b border-border-weak-base px-4 py-2.5">
            <h3 class="text-sm font-semibold text-v2-text-text-strong">{props.title}</h3>
            <button
              type="button"
              class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
              onClick={() => props.onClose()}
            >
              <IconX class="size-4" />
            </button>
          </div>

          <div class="px-4 py-3 text-xs leading-relaxed text-v2-text-text-base">{props.message}</div>

          <div class="flex items-center justify-end gap-2 border-t border-border-weak-base px-4 py-2.5">
            <button
              type="button"
              class="rounded border border-border-weak-base px-3 py-1 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
              disabled={busy()}
              onClick={() => props.onClose()}
            >
              {props.cancelLabel}
            </button>
            <button
              type="button"
              class="rounded px-3.5 py-1 text-xs font-medium hover:opacity-90 disabled:opacity-40"
              style={{
                "background-color": props.danger ? "var(--ssh-danger-solid)" : "var(--ssh-accent)",
                color: "var(--ssh-on-accent)",
              }}
              disabled={busy()}
              onClick={() => void handleConfirm()}
            >
              <Show when={busy()} fallback={props.confirmLabel}>
                ...
              </Show>
            </button>
          </div>
        </div>
      </div>
    </Portal>
  )
}
