// The event stream, read from the server's SSE endpoint.
//
// Every other operation is request/response, which the adapter expresses. The
// stream is the one call it cannot, so the reading of frames lives here.

import type { OpenCodeEvent as ProtocolEvent } from "@opencode/protocol/groups/event"
import type { LocationPublicRef, SessionGoal } from "../heyapi/types.gen"

export type OpenCodeEvent = ProtocolEvent | {
  readonly type: "session.goal.changed"
  readonly id: string
  readonly created: number
  readonly location?: LocationPublicRef
  readonly data: { readonly sessionID: string; readonly goal: SessionGoal | null }
}

export type EventStreamConfig = {
	readonly baseUrl?: string
	readonly headers?: Record<string, string>
	readonly fetch?: typeof globalThis.fetch
}

const FRAME = "\n\n"
const decoder = new TextDecoder()

/**
 * subscribeEvents yields each event the server sends until the signal aborts.
 *
 * `onActivity` runs for every chunk that arrives, keepalives included, so the
 * caller can tell a quiet stream from a dead one.
 */
export async function* subscribeEvents(
	config: EventStreamConfig,
	signal: AbortSignal,
	onActivity: () => void,
): AsyncGenerator<OpenCodeEvent> {
	const base = config.baseUrl || globalThis.location?.origin || ""
	const url = new URL("api/event", base.endsWith("/") ? base : `${base}/`)
	const send = config.fetch ?? globalThis.fetch
	const response = await send(url.href, {
		signal,
		headers: { Accept: "text/event-stream", ...(config.headers ?? {}) },
	})

	if (!response.ok || !response.body) throw new Error(`event stream failed with status ${response.status}`)

	const reader = response.body.getReader()
	let buffer = ""

	try {
		while (true) {
			const chunk = await reader.read()
			if (chunk.done) return
			onActivity()
			buffer += decoder.decode(chunk.value, { stream: true })

			let boundary = buffer.indexOf(FRAME)
			while (boundary !== -1) {
				const event = parseFrame(buffer.slice(0, boundary))
				buffer = buffer.slice(boundary + FRAME.length)
				if (event) yield event
				boundary = buffer.indexOf(FRAME)
			}
		}
	} finally {
		await reader.cancel().catch(() => {})
	}
}

/** parseFrame reads one SSE frame, which carries its event as JSON in `data:`. */
function parseFrame(frame: string) {
	const data: string[] = []
	for (const line of frame.split("\n")) {
		if (!line.startsWith("data:")) continue
		data.push(line.slice("data:".length).trimStart())
	}
	if (data.length === 0) return undefined

	try {
		const value = JSON.parse(data.join("\n")) as { type?: unknown }
		return typeof value.type === "string" ? (value as OpenCodeEvent) : undefined
	} catch {
		return undefined
	}
}
