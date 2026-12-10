// The event stream, read from the server's SSE endpoint.
//
// Every other operation is request/response, which the adapter expresses. The
// stream is the one call it cannot, so the reading of frames lives here.

import type { OpenCodeEvent as ProtocolEvent } from "@opencode/protocol/groups/event"
import type { LocationPublicRef, ModelRef, SessionGoal } from "../heyapi/types.gen"

import { ClientError } from "../client-error.js"
import { apiBaseUrl } from "../heyapi-adapter/index.js"

export type OpenCodeEvent =
  | ProtocolEvent
  | {
      readonly type: "session.goal.changed"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: { readonly sessionID: string; readonly goal: SessionGoal | null }
    }
  | {
      readonly type: "session.team.changed"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: { readonly sessionID: string; readonly team: string; readonly model?: ModelRef }
    }
  | {
      readonly type: "session.prewalk.armed"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: {
        readonly sessionID: string
        readonly target?: ModelRef
        readonly auto?: boolean
        readonly source?: string
      }
    }
  | {
      readonly type: "session.prewalk.disarmed"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: { readonly sessionID: string; readonly reason?: string }
    }
  | {
      readonly type: "session.prewalk.decision"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: {
        readonly sessionID: string
        readonly route?: string
        readonly probability?: number
        readonly armed?: boolean
        readonly reported?: boolean
        readonly escalated?: boolean
      }
    }
  | {
      readonly type: "session.hook.stop"
      readonly id: string
      readonly created: number
      readonly location?: LocationPublicRef
      readonly data: { readonly sessionID: string; readonly reason?: string }
    }

export type EventStreamConfig = {
	readonly baseUrl?: string
	readonly headers?: Record<string, string>
	readonly fetch?: typeof globalThis.fetch
}

const FRAME = "\n\n"
const maxFrameBytes = 16 * 1024 * 1024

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
	const base = apiBaseUrl(config.baseUrl || globalThis.location?.origin || "")
	const send = config.fetch ?? globalThis.fetch
	const decoder = new TextDecoder()
	let response: Response
	try {
		response = await send(`${base}/api/event`, {
			signal,
			headers: { Accept: "text/event-stream", ...(config.headers ?? {}) },
		})
	} catch (cause) {
		throw new ClientError("Transport", { cause })
	}

	if (!response.ok || !response.body) {
		if (response.status === 401 && typeof globalThis.dispatchEvent === "function" && typeof CustomEvent === "function") {
			globalThis.dispatchEvent(new CustomEvent("pinecode:unauthorized"))
		}
		throw new ClientError("UnexpectedStatus", { cause: { status: response.status } })
	}

	const reader = response.body.getReader()
	let buffer = ""

	try {
		while (true) {
			const chunk = await reader.read()
			if (chunk.done) {
				if (buffer.trim() && buffer.includes("data:")) throw new ClientError("MalformedResponse")
				return
			}
			onActivity()
			buffer += decoder.decode(chunk.value, { stream: true })

			buffer = buffer.replaceAll("\r\n", "\n")
			let boundary = buffer.indexOf(FRAME)
			while (boundary !== -1) {
				if (boundary > maxFrameBytes) throw new ClientError("SseEventTooLarge")
				const event = parseFrame(buffer.slice(0, boundary))
				buffer = buffer.slice(boundary + FRAME.length)
				if (event) yield event
				boundary = buffer.indexOf(FRAME)
			}
			if (buffer.length > maxFrameBytes) throw new ClientError("SseEventTooLarge")
		}
	} catch (cause) {
		if (cause instanceof ClientError) throw cause
		throw new ClientError("Transport", { cause })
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
		const raw = data.join("\n")
		if (new TextEncoder().encode(raw).length > maxFrameBytes) throw new ClientError("SseEventTooLarge")
		const value = JSON.parse(raw) as { type?: unknown } | null
		if (typeof value?.type !== "string") throw new ClientError("MalformedResponse")
		return value as OpenCodeEvent
	} catch (cause) {
		if (cause instanceof ClientError) throw cause
		throw new ClientError("MalformedResponse", { cause })
	}
}
