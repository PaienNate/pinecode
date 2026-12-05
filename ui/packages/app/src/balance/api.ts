import { createApi } from "@opencode/client/heyapi-adapter"
import type { ServerSDK } from "@/runtime/server/client"
import { authTokenFromCredentials } from "@/runtime/server/api"

/** Resolve the live server endpoint for each operation, including credentials. */
export function balanceApi(sdk: ServerSDK, fetcher?: typeof fetch) {
  const http = sdk.http
  return createApi({ baseUrl: http.url, fetch: fetcher, headers: http.password ? { Authorization: `Basic ${authTokenFromCredentials({ password: http.password })}` } : undefined })
}
