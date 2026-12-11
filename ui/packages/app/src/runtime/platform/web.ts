import { writeClipboard } from "@opencode/session-ui/copy"
import { createBrowserDraftStore } from "@/runtime/persistence/drafts"
import { basePath, withBasePath } from "./base-path"
import type { Platform } from "./platform"

const SETTINGS_WINDOW_NAME = "opencode-settings"

function detectWebOS(): "macos" | "windows" | "linux" | undefined {
  if (typeof navigator === "undefined") return undefined
  const source = `${navigator.platform ?? ""} ${navigator.userAgent ?? ""}`.toLowerCase()
  if (source.includes("win")) return "windows"
  if (source.includes("mac")) return "macos"
  if (source.includes("linux") || source.includes("x11")) return "linux"
  return undefined
}

function isLoopbackOrigin() {
  if (typeof window === "undefined") return false
  const host = window.location.hostname.toLowerCase()
  return host === "localhost" || host === "127.0.0.1" || host === "::1" || host === "[::1]"
}

export class NativePickerUnavailableError extends Error {
  constructor() {
    super("Native directory picker is unavailable")
    this.name = "NativePickerUnavailableError"
  }
}

function filenameFromDisposition(header: string | null, fallback: string) {
  if (!header) return fallback
  const match = /filename="?([^";]+)"?/i.exec(header)
  return match?.[1]?.trim() || fallback
}

export function createWebPlatform(version: string | undefined) {
  const loopback = isLoopbackOrigin()
  const platform: Platform = {
    platform: "web",
    os: detectWebOS(),
    settingsWindow: typeof window !== "undefined" && window.name === SETTINGS_WINDOW_NAME,
    revealPath: loopback
      ? async (path: string) => {
          const response = await fetch(withBasePath("/api/location/reveal"), {
            method: "POST",
            credentials: "same-origin",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ path }),
          })
          if (!response.ok) {
            const text = await response.text().catch(() => "")
            throw new Error(text || `HTTP ${response.status}`)
          }
          const data = (await response.json()) as { revealed?: boolean }
          return Boolean(data.revealed)
        }
      : undefined,
    openPath: loopback
      ? async (path: string, app?: string) => {
          const response = await fetch(withBasePath("/api/location/open-path"), {
            method: "POST",
            credentials: "same-origin",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(app ? { path, app } : { path }),
          })
          if (!response.ok) {
            const text = await response.text().catch(() => "")
            throw new Error(text || `HTTP ${response.status}`)
          }
        }
      : undefined,
    openDirectoryPickerDialog: loopback
      ? async (opts) => {
          const response = await fetch(withBasePath("/api/location/pick-directory"), {
            method: "POST",
            credentials: "same-origin",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ title: opts?.title ?? "" }),
          })
          if (!response.ok) {
            throw new NativePickerUnavailableError()
          }
          const data = (await response.json()) as { path?: string; cancelled?: boolean; unavailable?: boolean }
          if (data.unavailable) {
            throw new NativePickerUnavailableError()
          }
          if (data.cancelled || !data.path) {
            return null
          }
          return data.path
        }
      : undefined,
    async exportDebugLogs() {
      const response = await fetch(withBasePath("/api/config/logs/export"), {
        method: "GET",
        credentials: "same-origin",
        cache: "no-store",
      })
      if (!response.ok) {
        const text = await response.text().catch(() => "")
        throw new Error(text || `HTTP ${response.status}`)
      }
      const blob = await response.blob()
      const filename = filenameFromDisposition(response.headers.get("Content-Disposition"), "pinecode-logs.zip")
      const objectUrl = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = objectUrl
      anchor.download = filename
      anchor.style.display = "none"
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 10_000)
      return filename
    },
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
