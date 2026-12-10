import { writeClipboard } from "@opencode/session-ui/copy"
import { createBrowserDraftStore } from "@/runtime/persistence/drafts"
import { basePath, withBasePath } from "./base-path"
import type { Platform } from "./platform"

const SETTINGS_WINDOW_NAME = "opencode-settings"

export function createWebPlatform(version: string | undefined) {
  const platform: Platform = {
    platform: "web",
    settingsWindow: typeof window !== "undefined" && window.name === SETTINGS_WINDOW_NAME,
    openSettingsWindow(url) {
      const popup = window.open(url, SETTINGS_WINDOW_NAME, "popup,width=980,height=720")

      if (!popup) return false
      popup.focus()

      return true
    },
    draftStore: createBrowserDraftStore(),
    version,
    openExternal(value) {
      if (!URL.canParse(value)) return
      const url = new URL(value)

      if (url.protocol !== "http:" && url.protocol !== "https:" && url.protocol !== "mailto:") return
      window.open(url.href, "_blank", "noopener,noreferrer")
    },
    async writeClipboardText(text) {
      const ok = await writeClipboard(text)
      if (!ok) throw new Error("Clipboard write failed")
    },
    restart: () => Promise.resolve(window.location.reload()),
    async notify(title, description, onClick) {
      if (!("Notification" in window)) return

      const permission =
        Notification.permission === "default"
          ? await Notification.requestPermission().catch(() => "denied")
          : Notification.permission

      if (permission !== "granted") return

      if (document.visibilityState === "visible" && document.hasFocus()) return

      const notification = new Notification(title, {
        body: description ?? "",
        icon: withBasePath("/favicon.ico"),
      })

      notification.onclick = () => {
        window.focus()
        onClick?.()
        notification.close()
      }
    },
  }

  return {
    platform,
    currentServerUrl: getCurrentServerUrl(),
  }
}

export function getCurrentServerUrl() {
  if (import.meta.env.VITE_OPENCODE_SERVER_MODE === "none") return undefined

  // A build under a base path reaches the server through the same prefix.
  return location.origin + basePath
}
