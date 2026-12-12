const MEDIA_REF = /^media:([0-9a-f]{64})$/

/** `mediaRefs: false` reads stored media as inline bytes, for callers such as export that need self-contained messages. */
export type MediaRequestOptions = { readonly mediaRefs?: false } | undefined

/** The blob hash in a `media:<hash>` ref, the only form the server sends stored media in. */
export function mediaHashFromUri(uri: string | undefined): string | undefined {
  if (!uri) return undefined

  return MEDIA_REF.exec(uri)?.[1]
}

import type { ContractApi } from "../heyapi-adapter/index.js"

type Options = NonNullable<MediaRequestOptions> & { headers?: HeadersInit; signal?: AbortSignal }

type MediaCall<F> = F extends (input: infer I) => infer R
  ? ((input: I, options?: Options) => R) & { readonly [K in keyof F]: F[K] }
  : never

/** A contract client whose three media reads can also ask for inline bytes. */
export type MediaClient<T extends { session: object }> = Omit<T, "session"> & {
  session: Omit<T["session"], "message" | "inbox"> & {
    message: Omit<T["session"] extends { message: infer M } ? M : never, "list" | "get"> & {
      list: MediaCall<T["session"] extends { message: { list: infer F } } ? F : never>
      get: MediaCall<T["session"] extends { message: { get: infer F } } ? F : never>
    }
    inbox: Omit<T["session"] extends { inbox: infer I } ? I : never, "list"> & {
      list: MediaCall<T["session"] extends { inbox: { list: infer F } } ? F : never>
    }
  }
}

type OperationMeta<I, O> = {
  readonly queryKey: (input?: I) => readonly unknown[]
  readonly queryOptions: (input: I, options?: Options) => { readonly queryKey: readonly unknown[]; readonly queryFn: (context: { signal: AbortSignal }) => Promise<O> }
  readonly mutationOptions: (options?: Options) => { readonly mutationKey: readonly unknown[]; readonly mutationFn: (input: I) => Promise<O> }
}

/** Negotiate references only when the caller can resolve them. */
export function withMediaRefs<T extends ContractApi>(api: T): MediaClient<T> {
  function media<I, O>(call: ((input: I, options?: Options) => Promise<O>) & OperationMeta<I, O>) {
    const wrapped = (input: I, options?: Options) => {
      const { mediaRefs, ...rest } = options ?? {}
      const headers = new Headers(rest.headers)
      if (mediaRefs !== false) headers.set("x-opencode-capabilities", "experimental-media-uri")
      return call(input, { ...rest, headers })
    }
    Object.defineProperties(wrapped, {
      queryKey: { value: call.queryKey },
      queryOptions: {
        value: (input: I, options?: Options) => ({
          queryKey: call.queryKey(input),
          queryFn: ({ signal }: { signal: AbortSignal }) => wrapped(input, { ...options, signal: options?.signal ?? signal }),
        }),
      },
      mutationOptions: {
        value: (options?: Options) => ({
          mutationKey: call.queryKey(),
          mutationFn: (input: I) => wrapped(input, options),
        }),
      },
    })
    return wrapped
  }
  return { ...api, session: { ...api.session,
    message: { ...api.session.message, list: media(api.session.message.list), get: media(api.session.message.get) },
    inbox: { ...api.session.inbox, list: media(api.session.inbox.list) },
  } } as unknown as MediaClient<T>
}
