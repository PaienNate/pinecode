// The plugin RPC surface.
//
// A plugin publishes a definition (its methods and its events). This turns that
// definition into calls on the contract's one `rpc.call` route and subscriptions
// on the shared event stream, so a plugin's server part is reachable through the
// same client as everything else.
//
// The wire shape is fixed by the contract: POST /api/rpc/{rpcID}/{method} takes
// `{ input }` and answers `{ output }`, where rpcID is the definition's id.

import type { OpenCodeEvent } from "@opencode/protocol/groups/event"
import type { Rpc as Schema } from "@opencode/schema/rpc"

import { SharedEvents } from "../shared-events.js"
import type { ContractApi } from "../heyapi-adapter/index.js"

/** What a call site may pass besides the method input. */
export type RpcCallOptions = {
	/** The Location the call runs in, sent as `location[directory]`. */
	readonly location?: { readonly directory?: string }
	readonly signal?: AbortSignal
	readonly headers?: HeadersInit
}

type EventStream = ReturnType<typeof SharedEvents.make<OpenCodeEvent>>

/** RpcClient is one definition, callable by its method names. */
export type RpcClient<D extends Schema.Definition> = {
	readonly [Name in keyof D["methods"]]: (
		input: Schema.Input<D["methods"][Name]["input"]>,
		options?: RpcCallOptions,
	) => Promise<Schema.Output<D["methods"][Name]["output"]>>
} & {
	readonly events: {
		/** on subscribes to one event the definition publishes and returns the unsubscribe. */
		on<Name extends keyof D["events"] & string>(
			name: Name,
			handler: (event: Schema.EventPayload<D, Name>) => void,
		): () => void
	}
}

/**
 * makeRpc builds the `rpc(definition)` entry point of a client.
 *
 * Every method becomes one call on the shared route, and every event becomes one
 * filtered subscription on the shared stream, so a definition costs no extra
 * transport.
 */
export function makeRpc(api: ContractApi, events: EventStream) {
	return function rpc<D extends Schema.Definition>(definition: D): RpcClient<D> {
		const methods: Record<string, unknown> = {}

		for (const name of Object.keys(definition.methods)) {
			methods[name] = (input: unknown, options?: RpcCallOptions) =>
				api.rpc
					.call(
						{ rpcID: definition.id, method: name, location: options?.location, input },
						{ signal: options?.signal, headers: options?.headers },
					)
					.then((answer) => answer?.output)
		}

		return {
			...methods,
			events: {
				on<Name extends keyof D["events"] & string>(
					name: Name,
					handler: (event: Schema.EventPayload<D, Name>) => void,
				) {
					const controller = new AbortController()
					const type = `rpc.${definition.id}.${name}`
					// SAFETY: the event type is built from the definition's own id, so it is one of `rpc.${string}`.
					const stream = events.subscribe({ types: [type as `rpc.${string}`], signal: controller.signal })

					void (async () => {
						try {
							for await (const event of stream) {
								// The stream always opens with server.connected; the caller asked for its own event.
								if (event.type === "server.connected") continue
								// SAFETY: the subscription was filtered to this definition's event type just above.
								handler(event as unknown as Schema.EventPayload<D, Name>)
							}
						} catch {
							// A stream that ends is not a failed call: the next `on` reconnects.
						}
					})()

					return () => controller.abort()
				},
			},
		} as unknown as RpcClient<D>
	}
}
