import type { ContractApi } from "../heyapi-adapter/index.js"

const MEDIA_REF = /^media:([0-9a-f]{64})$/

/** `mediaRefs: false` reads stored media as inline bytes, for callers such as export that need self-contained messages. */
export type MediaRequestOptions = { readonly mediaRefs?: false } | undefined

/** The blob hash in a `media:<hash>` ref, the only form the server sends stored media in. */
export function mediaHashFromUri(uri: string | undefined): string | undefined {
  if (!uri) return undefined

  return MEDIA_REF.exec(uri)?.[1]
}

/**
 * withMediaRefs returns the client unchanged.
 *
 * Stored media comes back as `media:<hash>` refs only while the server serves
 * that form, and this one sends inline bytes. The hook stays so call sites keep
 * their shape when it changes.
 */
export function withMediaRefs(api: ContractApi): ContractApi {
  return api
}
