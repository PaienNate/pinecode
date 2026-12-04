export * as OpenCode from "./client.js"

import { SharedEvents } from "../shared-events.js"
import { createApi } from "../heyapi-adapter/index.js"
import { subscribeEvents } from "./events.js"
import { makeRpc } from "./rpc.js"

/** How a caller points the client at one server. */
export type ClientOptions = {
	readonly baseUrl?: string
	readonly headers?: Record<string, string>
	readonly fetch?: typeof globalThis.fetch
}

export type RequestOptions = { readonly signal?: AbortSignal; readonly headers?: HeadersInit }

export function make(options: ClientOptions) {
	const raw = createApi({ baseUrl: options.baseUrl, headers: options.headers, fetch: options.fetch })
	const events = SharedEvents.make((signal, onActivity) =>
		subscribeEvents({ baseUrl: options.baseUrl, headers: options.headers, fetch: options.fetch }, signal, onActivity),
	)
	return {
		...raw,
		rpc: Object.assign(makeRpc(raw, events), raw.rpc),
		event: events,
	}
}
