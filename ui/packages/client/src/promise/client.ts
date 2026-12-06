export * as OpenCode from "./client.js"

import { SharedEvents } from "../shared-events.js"
import { createApi, type ContractApi } from "../heyapi-adapter/index.js"
import type { ConsoleApi } from "../legacy-console.js"
import { legacyTransports } from "../legacy-pty.js"
import { subscribeEvents, type OpenCodeEvent } from "./events.js"

/** How a caller points the client at one server. */
export type ClientOptions = {
	readonly baseUrl?: string
	readonly headers?: Record<string, string>
	readonly fetch?: typeof globalThis.fetch
}

export type RequestOptions = { readonly signal?: AbortSignal; readonly headers?: HeadersInit }

/** The contract client plus the frozen console surface older external servers still serve. */
type CompatClient = ContractApi & ConsoleApi & { event: ReturnType<typeof SharedEvents.make<OpenCodeEvent>> }

export function make(options: ClientOptions): CompatClient {
	const raw = createApi({ baseUrl: options.baseUrl, headers: options.headers, fetch: options.fetch }, true)
	const events = SharedEvents.make((signal, onActivity) =>
		subscribeEvents({ baseUrl: options.baseUrl, headers: options.headers, fetch: options.fetch }, signal, onActivity),
	)
	const client = {
		...raw,
		event: events,
	}
	legacyTransports.set(client, options)
	return client as CompatClient
}
