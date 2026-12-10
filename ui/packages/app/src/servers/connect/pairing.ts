import { Option, Schema } from "effect"
import { normalizeServerUrl } from "@/runtime/server/registry"

export function serverAddress(value: string) {
  if (value.includes("://") && !/^https?:\/\//.test(value.trim())) return
  const normalized = normalizeServerUrl(value)

  if (!normalized || !URL.canParse(normalized)) return
  const url = new URL(normalized)

  if (url.protocol !== "http:" && url.protocol !== "https:") return

  if (url.username || url.password || url.search || url.hash) return

  return normalized
}

const CODE = /^[A-Za-z0-9_-]+$/

const decodePayload = Schema.decodeUnknownOption(
  Schema.fromJsonString(
    Schema.Struct({ code: Schema.String, urls: Schema.Array(Schema.String), name: Schema.optional(Schema.String) }),
  ),
)

// `opencode pair` prints links carrying a single-use code that the server exchanges for a session token.
// Its QR code carries the same code with every reachable server address as {"code","urls","name"?} JSON.
export function pairingLink(value: string) {
  const trimmed = value.trim()

  if (trimmed.startsWith("{")) {
    const payload = Option.getOrUndefined(decodePayload(trimmed))

    if (!payload || !CODE.test(payload.code)) return
    const urls = [...new Set(payload.urls)].map(serverAddress)

    if (urls.length === 0 || urls.some((url) => url === undefined)) return

    return { urls: urls.filter((url) => url !== undefined), code: payload.code, name: payload.name }
  }

  const url = URL.parse(trimmed)

  if (!url || (url.protocol !== "http:" && url.protocol !== "https:")) return
  const code = /^\/auth\/connect\/([^/]+)$/.exec(url.pathname)?.[1]
  const address = serverAddress(url.origin)

  if (!code || !CODE.test(code) || !address) return

  return { urls: [address], code }
}

// A server address typed where a pairing link was expected: a host with no path, so a bare code or a cut-off link
// is not mistaken for a server. Paths stay allowed in the password form, where servers behind a proxy prefix live.
export function bareServerAddress(value: string) {
  const address = serverAddress(value)

  if (!address) return
  const url = new URL(address)

  if (url.pathname !== "/") return

  if (url.hostname !== "localhost" && !url.hostname.includes(".") && !url.hostname.startsWith("[") && !url.port) return

  return address
}

// Servers before one-time links paired with `/connect#<credentials>` or `/connect?data=<credentials>`.
export function legacyPairingLink(value: string) {
  const url = URL.parse(value.trim())

  if (!url || (url.protocol !== "http:" && url.protocol !== "https:")) return false

  return url.pathname === "/connect" && (url.hash.length > 1 || url.searchParams.has("data"))
}

export type Pairing = { readonly url: string; readonly password: string }

export type Redeemed =
  | { readonly type: "paired"; readonly pairing: Pairing }
  | { readonly type: "expired" }
  | { readonly type: "unreachable" }

// Pairing link redemption is retired on PineCode (direct URL + password auth).
export function redeemPairingLink(_link: { urls: ReadonlyArray<string>; code: string }): Promise<Redeemed> {
  return Promise.resolve({ type: "unreachable" })
}
