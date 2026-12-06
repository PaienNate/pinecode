import { apiBaseUrl } from "./heyapi-adapter/index.js"

export type LegacyTransport = {
  readonly baseUrl?: string
  readonly headers?: Record<string, string>
  readonly fetch?: typeof globalThis.fetch
}

export const legacyTransports = new WeakMap<object, LegacyTransport>()

/**
 * Compatibility with older external servers, not part of PineCode's HTTP API.
 *
 * `response.json()` answers `any`; `T` is what the caller knows the endpoint
 * returns, so the narrowing lives at the call site instead of everywhere.
 */
export async function legacyPtyRequest<T = unknown>(
  transport: LegacyTransport,
  path: string,
  options: RequestInit = {},
): Promise<T | undefined> {
  const headers = new Headers(transport.headers)
  new Headers(options.headers).forEach((value, key) => headers.set(key, value))
  const base = apiBaseUrl(transport.baseUrl ?? globalThis.location?.origin ?? "")
  const response = await (transport.fetch ?? globalThis.fetch)(`${base}/api/experimental/persistent-pty/${path}`, {
    ...options, method: "POST", headers,
  })
  if (!response.ok) throw new Error(`Legacy persistent terminal request failed (${response.status})`)
  if (response.status === 204 || response.headers.get("content-length") === "0") return undefined
  return (await response.json()) as T
}
