import { OpenCode, withMediaRefs, type MediaClient, type MediaRequestOptions, type OpenCodeClient } from "@opencode/client/promise"
import type { ServerConnection } from "@/runtime/server/registry"
import { decode64 } from "@/runtime/persistence/base64"

export function authTokenFromCredentials(input: { password: string }) {
  return btoa(`opencode:${input.password}`)
}

export function authFromToken(token: string | null) {
  const decoded = decode64(token ?? undefined)

  if (!decoded) return
  const separator = decoded.indexOf(":")

  if (separator === -1) return

  return {
    password: decoded.slice(separator + 1),
  }
}

/** `mediaRefs: false` reads stored media as inline bytes, for callers such as export that need self-contained messages. */
export type ServerRequestOptions = MediaRequestOptions

export function createApiForServer(input: { server: ServerConnection.HttpBase; fetch?: typeof globalThis.fetch }): ServerApi {
  return withMediaRefs(
    OpenCode.make({
      baseUrl: input.server.url,
      fetch: input.fetch,
      headers: input.server.password
        ? {
            Authorization: `Basic ${authTokenFromCredentials({
              password: input.server.password,
            })}`,
          }
        : undefined,
    }),
  )
}

/**
 * The server's ranged read of one file, for media elements. They cannot send the Authorization header, and a credential
 * never goes in a DOM URL, so a server that needs a password has none: its media downloads through the API instead.
 */
export function fileStreamUrl(server: ServerConnection.HttpBase, input: { path: string; directory: string }) {
  if (server.password) return

  const url = new URL(
    `api/fs/read/${input.path.split("/").map(encodeURIComponent).join("/")}`,
    server.url.endsWith("/") ? server.url : `${server.url}/`,
  )

  url.searchParams.set("location[directory]", input.directory)

  return url.href
}

/**
 * Direct browser download URL for personal files when cookie authentication is used (no Basic Auth password).
 * Returning a direct URL lets the browser stream downloads natively under the click user gesture on mobile & desktop.
 */
export function personalFileDownloadUrl(server: ServerConnection.HttpBase, path: string): string | undefined {
  if (server.password) return undefined
  const raw = server.url.trim()
  const origin = typeof window !== "undefined" ? window.location.href : undefined
  let base: URL
  try {
    if (raw) {
      const withSlash = raw.endsWith("/") ? raw : `${raw}/`
      base = origin ? new URL(withSlash, origin) : new URL(withSlash)
    } else if (origin) {
      base = new URL("/", origin)
    } else {
      return undefined
    }
  } catch {
    return undefined
  }

  const url = new URL("api/personal/files/download", base)
  url.searchParams.set("path", path)

  return url.href
}

export type ServerApi = MediaClient<OpenCodeClient>
